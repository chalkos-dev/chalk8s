package agent

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"path/filepath"
	"time"

	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/etcd"
	kpki "github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/pki"
)

// A rollout's reboot of a control plane whose etcd member is a voter or learner takes etcd's
// restart reservation in the node's name before its drain, as a renewal does before it restarts
// the member, and releases it once the node is back with a healthy voter. The other control planes
// wait with their renewals and reboots meanwhile. rebootRestartTTL bounds the reservation of a node
// that never comes back: the longest drain, MaxDrainTimeout, then a minute or two for the hand-off
// of etcd's leadership and the release of the VIPs, then the shutdown, the firmware and the boot of
// a real machine, etcd catching up and the Node Ready, which twenty minutes leave room for.
const rebootRestartTTL = MaxDrainTimeout + 20*time.Minute

// RestartArgs name the node whose etcd member a reboot restarts.
type RestartArgs struct {
	Node string `json:"node"`
}

// RestartReserved is what ReserveRestart did: whether it holds the reservation for the node, for
// how long, and why it needs none.
type RestartReserved struct {
	Reserved bool   `json:"reserved"`
	TTL      string `json:"ttl,omitempty"`
	Message  string `json:"message"`
}

// ReserveRestart reserves the restart of node's etcd member for its reboot, for rebootRestartTTL,
// once etcd keeps its quorum without it. A node that is no etcd member, or one of fewer than three
// voters, needs no reservation. While another node holds the reservation, or etcd would lose its
// quorum, it fails, and the rollout's action asks again.
func (a *Agent) ReserveRestart(ctx context.Context, node string) (RestartReserved, error) {
	k := a.k
	ctx, cancel := k.etcdRequest(ctx)
	defer cancel()
	cli, members, unhealthy, _, err := k.etcdState(ctx)
	if err != nil {
		return RestartReserved{}, err
	}
	defer cli.Close()
	if _, ok := memberNamed(members, node); !ok {
		return RestartReserved{Message: fmt.Sprintf("%s is no etcd member", node)}, nil
	}
	if _, err := reserveEtcdRestart(ctx, cli, members, unhealthy, node, rebootRestartTTL); err != nil {
		return RestartReserved{}, err
	}
	if holder, err := cli.Reserved(ctx, etcdRestartKey); err != nil || holder != node {
		// Fewer than three voters reserve nothing.
		return RestartReserved{Message: fmt.Sprintf("etcd has fewer than three voters; %s reboots without the restart reservation", node)}, err
	}
	log.Printf("kubernetes: %s reserved the restart of its etcd member for its reboot", node)
	return RestartReserved{Reserved: true, TTL: rebootRestartTTL.String(), Message: fmt.Sprintf("%s holds etcd's restart reservation for %s at most", node, rebootRestartTTL)}, nil
}

// RestartReleased is what ReleaseRestart did: whether it deleted node's reservation.
type RestartReleased struct {
	Released bool `json:"released"`
}

// ReleaseRestart deletes etcd's restart reservation while node holds it, once node's etcd member,
// if it has one, is a healthy voter again; until then it fails, and the rollout's action asks
// again. A reservation another node holds stays.
func (a *Agent) ReleaseRestart(ctx context.Context, node string) (bool, error) {
	k := a.k
	ctx, cancel := k.etcdRequest(ctx)
	defer cancel()
	cli, members, unhealthy, _, err := k.etcdState(ctx)
	if err != nil {
		return false, err
	}
	defer cli.Close()
	if m, ok := memberNamed(members, node); ok {
		switch {
		case m.Learner:
			return false, fmt.Errorf("waiting for %s's etcd member to be a voter again", node)
		case unhealthy[m.ID] != nil:
			return false, fmt.Errorf("waiting for %s's etcd member to be healthy again: %w", node, unhealthy[m.ID])
		}
	}
	released, err := cli.Release(ctx, etcdRestartKey, node)
	if released {
		log.Printf("kubernetes: %s released etcd's restart reservation", node)
	}
	return released, err
}

// releaseRenewal releases the restart reservation the last renewal took once the restart is
// over: the node's etcd member serves the certificate the renewal wrote and is a healthy voter. It
// deletes the reservation only while it is still on the renewal's lease, so one a reboot took in
// the node's name, which moved it to a longer lease, stays until etcd-restart-release. A
// reservation it cannot release yet, or that etcd does not answer for, is tried again on the next
// tick; its lease ends it at the latest.
func (k *side) releaseRenewal(ctx context.Context) {
	k.mu.Lock()
	lease := k.renewalLease
	k.mu.Unlock()
	if lease == 0 {
		return
	}
	done, err := k.renewalRestarted(ctx, lease)
	if err != nil {
		log.Printf("kubernetes: the restart reservation of the renewal stays: %v", err)
		return
	}
	if done {
		k.mu.Lock()
		if k.renewalLease == lease {
			k.renewalLease = 0
		}
		k.mu.Unlock()
	}
}

// renewalRestarted releases the renewal's reservation on lease once the node's member restarted on
// the renewed certificate and is a healthy voter, and reports whether nothing is left to release.
func (k *side) renewalRestarted(ctx context.Context, lease int64) (bool, error) {
	cp, err := k.etcdMember()
	if err != nil {
		return false, err
	}
	local, err := url.Parse(k.localEtcd(cp.cluster))
	if err != nil {
		return false, err
	}
	sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = servesFile(sctx, local.Host, filepath.Join(k.state.PKI, kpki.FileEtcdServer))
	cancel()
	if err != nil {
		return false, fmt.Errorf("etcd %w", err)
	}
	ctx, cancel = k.etcdRequest(ctx)
	defer cancel()
	cli, members, unhealthy, _, err := k.etcdState(ctx)
	if err != nil {
		return false, err
	}
	defer cli.Close()
	m, ok := memberNamed(members, cp.name)
	switch {
	case !ok:
		return false, fmt.Errorf("etcd lists no member %s", cp.name)
	case m.Learner:
		return false, fmt.Errorf("its etcd member is a learner")
	case unhealthy[m.ID] != nil:
		return false, fmt.Errorf("its etcd member is unhealthy: %w", unhealthy[m.ID])
	}
	released, err := cli.ReleaseLease(ctx, etcdRestartKey, cp.name, lease)
	if err != nil {
		return false, err
	}
	if released {
		log.Printf("kubernetes: released the restart reservation of the renewal of the control plane's certificates")
	}
	return true, nil
}

// memberNamed is the member of the name.
func memberNamed(members []etcd.Member, name string) (etcd.Member, bool) {
	for _, m := range members {
		if m.Name != "" && m.Name == name {
			return m, true
		}
	}
	return etcd.Member{}, false
}
