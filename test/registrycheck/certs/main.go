// certs writes, for the VM check registry, the files of a node that serves the cluster registry
// at 127.0.0.1 and of its clients, from a new cluster CA:
//
//   - credentials/: the node's certificate and key, as chalkd grants them to k8s-registry;
//
//   - trust/: the node's trust, as chalkd keeps it in /run/chalkos/node;
//
//   - admin/ and reader/: a client file's certificate and key of the role, with the cluster CA, as
//     skopeo's --cert-dir takes them: client.cert, client.key and ca.crt;
//
//   - anonymous/: the cluster CA alone, ca.crt.
//
//     certs DIR
package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/chalkos-dev/chalkos/pkg/nodetrust"
	"github.com/chalkos-dev/chalkos/pkg/pki"
	"github.com/chalkos-dev/chalkos/pkg/trustlists"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: certs DIR")
		os.Exit(2)
	}
	if err := write(os.Args[1], time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, "certs:", err)
		os.Exit(1)
	}
}

func write(dir string, now time.Time) error {
	clusterCA, err := pki.NewClusterCA("lab", now)
	if err != nil {
		return err
	}
	nodeIssuer, err := pki.NewNodeIssuer(clusterCA, "lab", now)
	if err != nil {
		return err
	}
	node, err := pki.IssueNode(nodeIssuer, pki.NodeNames{CommonName: "r1", IPs: []net.IP{net.IPv4(127, 0, 0, 1)}}, now)
	if err != nil {
		return err
	}
	files := map[string]string{
		filepath.Join("credentials", nodetrust.CertificateCredential): node.Certificate,
		filepath.Join("credentials", nodetrust.KeyCredential):         node.Key,
		filepath.Join("anonymous", "ca.crt"):                          clusterCA.Certificate,
	}
	for _, role := range []pki.Role{pki.RoleAdmin, pki.RoleReader} {
		c, err := pki.IssueClient(clusterCA, "check-"+string(role), role, 24*time.Hour, now)
		if err != nil {
			return err
		}
		files[filepath.Join(string(role), "client.cert")] = c.Certificate
		files[filepath.Join(string(role), "client.key")] = c.Key
		files[filepath.Join(string(role), "ca.crt")] = clusterCA.Certificate
	}
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			return err
		}
	}
	return nodetrust.Write(filepath.Join(dir, "trust"), clusterCA.Certificate, trustlists.File{Cluster: "lab", NodeIssuer: nodeIssuer.Certificate}, node.Certificate)
}
