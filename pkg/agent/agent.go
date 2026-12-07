// Package agent is the k8s flavor's node agent, chalkos-k8s agent: on a control plane it runs the
// control plane's loop, which applies chalkos's add-ons and the Addon documents and approves the
// kubelets' serving certificates, renews the control plane's certificates and, until the node is
// an etcd member, joins it to the cluster. chalkos-k8s vip runs the VIP election beside it.
package agent

import (
	"context"
	"errors"
	"log"

	k8s "github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes"
)

// Agent is the node's Kubernetes side, as the flavor's service runs it.
type Agent struct{ k *side }

// New is the agent of the node with the options o.
func New(o Options) *Agent { return &Agent{k: newSide(o)} }

// Run runs the agent's loops until ctx ends: the control plane's on a bootstrapped control plane,
// the join on one that is neither bootstrapped nor left etcd, none on a worker. ready is called
// once they started. Each value of reload starts the control plane's loop again with the
// materials and documents the node holds now, as a delivery of new ones does.
func (a *Agent) Run(ctx context.Context, reload <-chan struct{}, ready func()) error {
	a.k.startLoops()
	if ready != nil {
		ready()
	}
	for {
		select {
		case <-ctx.Done():
			a.k.stop()
			return nil
		case <-reload:
			a.k.reloadControlPlane()
		}
	}
}

// RunVIP takes part in the cluster's VIP election until ctx ends, on a control plane of a cluster
// with VIPs, and releases the VIPs before it returns; elsewhere it waits for ctx alone. ready is
// called once it started.
func (a *Agent) RunVIP(ctx context.Context, ready func()) error {
	c, err := a.k.cluster()
	switch {
	case errors.Is(err, errNoCluster):
		log.Print("kubernetes: the node is in no cluster; it takes no part in the VIP election")
	case err != nil:
		return err
	}
	if ready != nil {
		ready()
	}
	if err != nil || c.Kind != k8s.KindControlPlane || len(c.VIP.Addresses) == 0 {
		<-ctx.Done()
		return nil
	}
	a.k.superviseVIP(ctx)
	return nil
}

// Status is the node's Kubernetes side as the agent sees it now.
func (a *Agent) Status(ctx context.Context) (*Status, error) { return a.k.status(ctx) }
