// Command chalkos-k8s-hooks is the k8s flavor's hook program, which chalkd runs in a transient unit
// per call:
//
//	chalkos-k8s-hooks [-socket PATH]
//
// -socket names the agent's socket, which the hooks ask what only the agent knows.
package main

import (
	"flag"

	"github.com/chalkos-dev/chalkos-k8s/pkg/agent"
	"github.com/chalkos-dev/chalkos-k8s/pkg/hooks"
	"github.com/chalkos-dev/chalkos/pkg/hook"
)

func main() {
	socket := flag.String("socket", agent.Socket, "the agent's socket")
	flag.Parse()
	hook.Serve(hooks.New(hooks.Options{Socket: *socket}).Handlers()...)
}
