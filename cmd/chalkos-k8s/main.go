// chalkos-k8s runs the k8s flavor's commands on a node:
//
//	chalkos-k8s render cluster IMAGEFACTS
//	chalkos-k8s check cluster DIR
//	chalkos-k8s render registry MARK
//	chalkos-k8s render frr
//	chalkos-k8s render bfd MARK
//	chalkos-k8s prepare [--vxlan-rule]
//	chalkos-k8s vxlan-rule [FILE]
//	chalkos-k8s controlplane [--firewall-mark MARK]
//	chalkos-k8s containerd-config FILE
//	chalkos-k8s registry-mirrors
//	chalkos-k8s registry-credentials
//	chalkos-k8s credential-provider
//	chalkos-k8s agent
//	chalkos-k8s vip
//
// render cluster renders the output k8s-cluster from the documents on standard input into the
// directory $OUT: the cluster they give on the image whose flavor facts are IMAGEFACTS, and the
// node's Kubernetes settings. check cluster checks what it rendered into DIR. render registry
// renders the output k8s-registry the same way: on a node that serves the cluster registry, the
// port of k8s-registry.service and the firewall table that marks it with MARK. render frr renders
// the output k8s-frr, FRR's config of the node's BGPSpeaker and BGPPeers, and render bfd the
// output k8s-bfd, the firewall table that marks the peers' BFD packets with MARK. prepare picks the
// node's addresses and writes the kubelet's files and, on a control plane, the control plane's
// certificates and static pods, from the cluster, the node's settings and the materials in
// $CREDENTIALS_DIRECTORY; with --vxlan-rule it then fills the firewall's VXLAN table from them.
// vxlan-rule fills that table from FILE, as prepare writes it, or empties it without FILE.
// controlplane makes etcd's directory on a control plane and, with --firewall-mark, loads the
// table that marks TCP to 6443, 2379 and 2380 with MARK there, and deletes it on a worker.
// containerd-config writes the pod sandbox's image of the Cluster document to FILE, which
// containerd imports. registry-mirrors writes containerd's hosts.toml of each registry the Mirror,
// Registry and ClusterRegistry documents name, and the node's certificate and key from
// $CREDENTIALS_DIRECTORY, which containerd presents to the cluster registry.
// registry-credentials writes the kubelet's credential provider files from the Registry documents and the passwords in
// $CREDENTIALS_DIRECTORY, and credential-provider is the provider the kubelet runs: it reads a
// CredentialProviderRequest on standard input and writes the response on standard output. agent
// runs the node's agent, which on a control plane runs the control plane's loop and its
// certificates' renewal or joins the node to the cluster; SIGHUP reloads the control plane's loop.
// vip runs the VIP election of a control plane.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes"
	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/credprovider"
	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/node"
	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/render"
	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/units"
	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/vxlan"
	"github.com/chalkos-dev/chalkos/pkg/refusals"
	"github.com/chalkos-dev/chalkos/pkg/tool"
)

const usage = `usage:
  chalkos-k8s render cluster IMAGEFACTS
  chalkos-k8s check cluster DIR
  chalkos-k8s render registry MARK
  chalkos-k8s render frr
  chalkos-k8s render bfd MARK
  chalkos-k8s prepare [--vxlan-rule]
  chalkos-k8s vxlan-rule [FILE]
  chalkos-k8s controlplane [--firewall-mark MARK]
  chalkos-k8s containerd-config FILE
  chalkos-k8s registry-mirrors
  chalkos-k8s registry-credentials
  chalkos-k8s credential-provider
  chalkos-k8s agent
  chalkos-k8s vip`

func main() {
	if err := run(os.Args[1:]); err != nil {
		printRefusal(err)
		fmt.Fprintln(os.Stderr, "chalkos-k8s:", err)
		os.Exit(1)
	}
}

// printRefusal prints a renderer's refusal on standard output in the format of refusals, so chalkd
// reports what the renderer refuses rather than that it failed. The message quotes values of the
// documents, which hold no secret's value.
func printRefusal(err error) {
	r, ok := errors.AsType[*refusals.Error](err)
	if !ok {
		return
	}
	x := r.Refusal
	x.Message = refusals.Printable(x.Message)
	if x.Check() != nil {
		return
	}
	if data, err := refusals.Encode([]refusals.Refusal{x}); err == nil {
		_, _ = os.Stdout.Write(data)
	}
}

// renderOutput renders an output from the renderer's input on standard input into $OUT.
func renderOutput(r func(render.Input, string) error) error {
	out := os.Getenv("OUT")
	if out == "" {
		return errors.New("OUT names no directory to render into")
	}
	in, err := render.ReadInput(os.Stdin)
	if err != nil {
		return err
	}
	return r(in, out)
}

func run(args []string) error {
	switch {
	case len(args) == 3 && args[0] == "render" && args[1] == "cluster":
		out := os.Getenv("OUT")
		if out == "" {
			return errors.New("OUT names no directory to render into")
		}
		in, err := render.ReadInput(os.Stdin)
		if err != nil {
			return err
		}
		return render.Cluster(in, args[2], out)
	case len(args) == 3 && args[0] == "render" && (args[1] == "registry" || args[1] == "bfd"):
		mark, err := units.ParseMark(args[2])
		if err != nil {
			return err
		}
		if args[1] == "bfd" {
			return renderOutput(func(in render.Input, out string) error { return render.BFD(in, mark, out) })
		}
		return renderOutput(func(in render.Input, out string) error { return render.Registry(in, mark, out) })
	case len(args) == 2 && args[0] == "render" && args[1] == "frr":
		return renderOutput(render.FRR)
	case len(args) == 3 && args[0] == "check" && args[1] == "cluster":
		return render.CheckCluster(args[2])
	case len(args) >= 1 && args[0] == "prepare" && (len(args) == 1 || len(args) == 2 && args[1] == "--vxlan-rule"):
		var firewall node.Firewall
		if len(args) == 2 {
			firewall = node.VXLANRule(vxlan.Default())
		}
		return node.State{Paths: node.DefaultPaths()}.Prepare(time.Now(), node.WaitForAddresses, firewall)
	case len(args) >= 1 && len(args) <= 2 && args[0] == "vxlan-rule":
		var file string
		if len(args) == 2 {
			file = args[1]
		}
		return vxlan.Default().Apply(file)
	case len(args) >= 1 && args[0] == "controlplane" && (len(args) == 1 || len(args) == 3 && args[1] == "--firewall-mark"):
		var mark string
		if len(args) == 3 {
			m, err := units.ParseMark(args[2])
			if err != nil {
				return fmt.Errorf("--firewall-mark %w", err)
			}
			mark = m
		}
		return units.ControlPlane(context.Background(), tool.ExecRunner{}, units.RunDir, units.EtcdDir, mark)
	case len(args) == 2 && args[0] == "containerd-config":
		return units.ContainerdConfig(units.RunDir, args[1])
	case len(args) == 1 && args[0] == "registry-mirrors":
		return units.RegistryMirrors(units.RunDir, units.CertsDir, os.Getenv("CREDENTIALS_DIRECTORY"))
	case len(args) == 1 && args[0] == "registry-credentials":
		return units.RegistryCredentials(units.RunDir, os.Getenv("CREDENTIALS_DIRECTORY"), kubernetes.CredentialProviderDir)
	case len(args) == 1 && (args[0] == "agent" || args[0] == "vip"):
		return runAgent(args[0] == "vip")
	case len(args) == 1 && args[0] == "credential-provider":
		return credprovider.Provide(kubernetes.CredentialProviderDir, os.Stdin, os.Stdout)
	}
	return errors.New(usage)
}
