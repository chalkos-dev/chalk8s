package agent

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/etcd"
	kpki "github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/pki"
)

// noEtcd bounds the renewal's requests to the node's etcd member on a node where none runs, as
// before etcd started after a boot.
func noEtcd(k *side) {
	k.timing.EtcdTimeout = time.Second
}

// renewLeaves renews n1's control-plane certificates once and reports whether they were issued
// again.
func renewLeaves(t *testing.T, s *testNode) (bool, error) {
	t.Helper()
	apiServer := filepath.Join(s.k.state.PKI, kpki.FileAPIServer)
	before, err := os.ReadFile(apiServer)
	if err != nil {
		t.Fatal(err)
	}
	err = s.k.controlPlaneRenewal().Renew(context.Background(), time.Now())
	after, _ := os.ReadFile(apiServer)
	return !bytes.Equal(after, before), err
}

func restartReserved(t *testing.T, cli *etcd.Client) string {
	t.Helper()
	holder, err := cli.Reserved(context.Background(), etcdRestartKey)
	if err != nil {
		t.Fatal(err)
	}
	return holder
}

// A renewal restarts the node's etcd member only while etcd keeps its quorum without it, and
// reserves the restart, so the other control planes and the rollout's etcd-quorum gate count the
// member as down meanwhile.
func TestControlPlaneRenewalKeepsEtcdQuorum(t *testing.T) {
	t.Parallel()
	s, cli, _ := memberNode(t, "cp2", "cp3")
	if renewed, err := renewLeaves(t, s); err != nil || !renewed {
		t.Fatalf("renewal with three healthy voters: renewed %v, %v", renewed, err)
	}
	if got := restartReserved(t, cli); got != "n1" {
		t.Errorf("restart reserved by %q, want n1", got)
	}
	// A renewal tried again while its reservation lasts goes ahead.
	if renewed, err := renewLeaves(t, s); err != nil || !renewed {
		t.Errorf("renewal again: renewed %v, %v", renewed, err)
	}
	st, err := agentOf(s).EtcdState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range st.Members {
		if down := m.Unhealthy != ""; down != (m.Name == "n1") {
			t.Errorf("member %s unhealthy %q while n1 restarts", m.Name, m.Unhealthy)
		}
	}
}

// While another control plane restarts its etcd member for a renewal, the node waits with its own.
func TestControlPlaneRenewalWaitsForAnotherRestart(t *testing.T) {
	t.Parallel()
	s, cli, _ := memberNode(t, "cp2", "cp3")
	if holder, err := cli.Reserve(context.Background(), etcdRestartKey, "cp2", etcdRestartTTL); err != nil || holder != "cp2" {
		t.Fatalf("reserve for cp2: %q, %v", holder, err)
	}
	renewed, err := renewLeaves(t, s)
	if err == nil || !strings.Contains(err.Error(), "waiting for etcd's quorum") || renewed {
		t.Errorf("renewal while cp2 restarts: renewed %v, %v", renewed, err)
	}
	if got := restartReserved(t, cli); got != "cp2" {
		t.Errorf("restart reserved by %q, want cp2", got)
	}
}

// Without a healthy quorum of the other voters the node waits; a single member renews.
func TestControlPlaneRenewalWaitsForQuorum(t *testing.T) {
	t.Parallel()
	s, cli, members := memberNode(t, "cp2", "cp3")
	stoppedMember(s)
	members["cp3"].Stop()
	renewed, err := renewLeaves(t, s)
	if err == nil || !strings.Contains(err.Error(), "without n1 etcd has 1 healthy voter of 3, fewer than the 2 its quorum needs") || renewed {
		t.Errorf("renewal while cp3 is down: renewed %v, %v", renewed, err)
	}
	if got := restartReserved(t, cli); got != "" {
		t.Errorf("restart reserved by %q while the renewal waits", got)
	}

	single, _, _ := memberNode(t)
	if renewed, err := renewLeaves(t, single); err != nil || !renewed {
		t.Errorf("renewal of etcd's only member: renewed %v, %v", renewed, err)
	}
}

// A node whose etcd member does not run, as before etcd started after a boot, renders its stale
// static pods, as restarting its member takes nothing of the quorum down.
func TestControlPlaneRenewalWithoutOwnEtcd(t *testing.T) {
	t.Parallel()
	s, _, members := memberNode(t, "cp2", "cp3")
	members["n1"].Stop()
	noEtcd(s.k)
	rendered := staleStaticPod(t, s.k.state)
	if renewed, err := renewLeaves(t, s); err != nil || renewed {
		t.Errorf("renewal of stale static pods: renewed %v, %v; want rendered only", renewed, err)
	}
	if got := readFile(t, filepath.Join(s.k.state.Manifests(), "kube-apiserver.json")); got != rendered {
		t.Error("the renewal did not render the stale static pod")
	}
}
