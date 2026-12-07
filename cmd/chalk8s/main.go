// chalk8s runs the k8s flavor's commands on a node:
//
//	chalk8s render cluster IMAGEFACTS
//	chalk8s check cluster DIR
//	chalk8s prepare [--vxlan-rule]
//	chalk8s vxlan-rule [FILE]
//
// render cluster renders the output chalk8s-cluster from the documents on standard input into the
// directory $OUT: the cluster they give on the image whose flavor facts are IMAGEFACTS, and the
// node's Kubernetes settings. check cluster checks what it rendered into DIR. prepare picks the
// node's addresses and writes the kubelet's files and, on a control plane, the control plane's
// certificates and static pods, from the cluster, the node's settings and the materials in
// $CREDENTIALS_DIRECTORY; with --vxlan-rule it then fills the firewall's VXLAN table from them.
// vxlan-rule fills that table from FILE, as prepare writes it, or empties it without FILE.
package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/chalkos-dev/chalk8s/pkg/kubernetes/node"
	"github.com/chalkos-dev/chalk8s/pkg/kubernetes/render"
	"github.com/chalkos-dev/chalk8s/pkg/kubernetes/vxlan"
)

const usage = `usage:
  chalk8s render cluster IMAGEFACTS
  chalk8s check cluster DIR
  chalk8s prepare [--vxlan-rule]
  chalk8s vxlan-rule [FILE]`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "chalk8s:", err)
		os.Exit(1)
	}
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
	}
	return errors.New(usage)
}
