// chalk8s runs the k8s flavor's commands on a node:
//
//	chalk8s render cluster IMAGEFACTS
//	chalk8s check cluster DIR
//
// render cluster renders the output chalk8s-cluster from the documents on standard input into the
// directory $OUT: the cluster they give on the image whose flavor facts are IMAGEFACTS, and the
// node's Kubernetes settings. check cluster checks what it rendered into DIR.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/chalkos-dev/chalk8s/pkg/kubernetes/render"
)

const usage = `usage:
  chalk8s render cluster IMAGEFACTS
  chalk8s check cluster DIR`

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
	}
	return errors.New(usage)
}
