package agent

import (
	"context"
	"fmt"

	k8s "github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes"
	knode "github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/node"
)

// Facts are what the facts hook answers of the node, which a descriptor reads as
// node.status.k8s. Every field is given on every node, empty where it does not apply.
type Facts struct {
	// Kind is controlplane, worker, or "" on a node whose config gives no cluster.
	Kind string `json:"kind"`
	// Phase is the node's phase of Status.
	Phase string `json:"phase"`
	// NodeReady is the status of the Node's Ready condition: True, False or Unknown, or why it
	// could not be read; empty before the node joined.
	NodeReady string `json:"nodeReady"`
	// AddonsApplied is set on a bootstrapped control plane once its loop applied the add-ons.
	AddonsApplied bool     `json:"addonsApplied"`
	Etcd          EtcdFact `json:"etcd"`
}

// EtcdFact is the node's part in etcd: whether it is a member, a voter or a learner, whether it
// leads, and the cluster's ID as 16 hex digits.
type EtcdFact struct {
	Member    bool   `json:"member"`
	Voter     bool   `json:"voter"`
	Learner   bool   `json:"learner"`
	Leader    bool   `json:"leader"`
	ClusterID string `json:"clusterId"`
}

// Facts are the node's facts now. Its part in etcd is asked of its own member on a control plane
// that may be one; a member that does not answer leaves the part empty.
func (a *Agent) Facts(ctx context.Context) (Facts, error) {
	k := a.k
	st, err := k.status(ctx)
	if err != nil {
		return Facts{}, err
	}
	f := Facts{Kind: st.Kind, Phase: st.Phase, NodeReady: st.NodeReady, AddonsApplied: st.AddonsApplied}
	if st.Kind != k8s.KindControlPlane || (st.Phase != PhaseBootstrapped && st.Phase != PhaseJoining) {
		return f, nil
	}
	e, err := k.etcdFact(ctx)
	if err != nil {
		k.hooks.EtcdLogf("the facts' etcd part: %v", err)
		return f, nil
	}
	f.Etcd = e
	return f, nil
}

// etcdFact asks the node's own etcd member what it is.
func (k *side) etcdFact(ctx context.Context) (EtcdFact, error) {
	c, err := k.cluster()
	if err != nil {
		return EtcdFact{}, err
	}
	share, err := k.state.ReadSecrets()
	if err != nil {
		return EtcdFact{}, err
	}
	if m, _, err := k.state.ReadMembership(); err != nil || m == knode.MembershipLeft {
		return EtcdFact{}, err
	}
	cli, err := k.dialEtcd(c, share)
	if err != nil {
		return EtcdFact{}, err
	}
	defer cli.Close()
	ctx, cancel := k.etcdRequest(ctx)
	defer cancel()
	local := k.localEtcd(c)
	st, err := cli.Status(ctx, local)
	if err != nil {
		return EtcdFact{}, fmt.Errorf("ask etcd at %s: %w", local, err)
	}
	own, err := cli.Local(ctx, local)
	if err != nil {
		return EtcdFact{}, err
	}
	return EtcdFact{
		Member:    true,
		Voter:     !own.Learner,
		Learner:   own.Learner,
		Leader:    st.Leader == st.Header.MemberId,
		ClusterID: fmt.Sprintf("%016x", st.Header.ClusterId),
	}, nil
}
