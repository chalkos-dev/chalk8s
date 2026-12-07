// Command chalkos-k8s-hooks is the k8s flavor's hook program, which chalkd runs in a transient unit
// per call:
//
//	chalkos-k8s-hooks [-socket PATH] [-vtysh PATH -speaker PATH]
//
// -socket names the agent's socket, which the hooks ask what only the agent knows. -vtysh names
// FRR's vtysh, which the status asks for the BGP sessions while the file -speaker exists.
package main

import (
	"flag"

	"github.com/chalkos-dev/chalkos-k8s/pkg/agent"
	"github.com/chalkos-dev/chalkos-k8s/pkg/hooks"
	"github.com/chalkos-dev/chalkos/pkg/hook"
)

func main() {
	socket := flag.String("socket", agent.Socket, "the agent's socket")
	vtysh := flag.String("vtysh", "", "FRR's vtysh")
	speaker := flag.String("speaker", "", "the file that exists while the node runs BGP")
	flag.Parse()
	hook.Serve(hooks.New(hooks.Options{Socket: *socket, Vtysh: *vtysh, Speaker: *speaker}).Handlers()...)
}
