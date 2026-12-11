package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/etcd"
	"github.com/chalkos-dev/chalkos/pkg/testwait"
)

// restartTTL is how long etcd's restart reservation lasts still.
func restartTTL(t *testing.T, cli *etcd.Client) time.Duration {
	t.Helper()
	r, err := cli.Reservation(context.Background(), etcdRestartKey)
	if err != nil {
		t.Fatal(err)
	}
	return r.TTL
}

// A reboot of a control plane reserves the restart of its etcd member for long enough to drain
// and boot it: a renewal, or the reboot of another control plane, waits meanwhile, and the
// rollout's etcd hooks count its member as down.
func TestReserveRestartForReboot(t *testing.T) {
	t.Parallel()
	s, cli, _ := memberNode(t, "cp2", "cp3")
	a := agentOf(s)
	ctx := context.Background()
	res, err := a.ReserveRestart(ctx, "cp2")
	if err != nil || !res.Reserved || res.TTL != "30m0s" {
		t.Fatalf("reserve cp2's reboot: %+v, %v", res, err)
	}
	if got := restartReserved(t, cli); got != "cp2" {
		t.Fatalf("restart reserved by %q, want cp2", got)
	}
	// Longer than a drain and a boot; bounded, so a node that never comes back blocks no one for
	// good.
	if ttl := restartTTL(t, cli); ttl <= MaxDrainTimeout || ttl > rebootRestartTTL {
		t.Errorf("the reservation lasts %v, want about %v", ttl, rebootRestartTTL)
	}
	// Asked again, as when the rollout's action retries, cp2 keeps it.
	if res, err := a.ReserveRestart(ctx, "cp2"); err != nil || !res.Reserved {
		t.Errorf("reserve cp2's reboot again: %+v, %v", res, err)
	}
	if renewed, err := renewLeaves(t, s); err == nil || !strings.Contains(err.Error(), "waiting for etcd's quorum") || renewed {
		t.Errorf("renewal while cp2 reboots: renewed %v, %v", renewed, err)
	}
	if _, err := a.ReserveRestart(ctx, "cp3"); err == nil || !strings.Contains(err.Error(), "waiting for etcd's quorum") {
		t.Errorf("reboot of cp3 while cp2 reboots: %v", err)
	}
	st, err := a.EtcdState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range st.Members {
		if down := m.Unhealthy != ""; down != (m.Name == "cp2") {
			t.Errorf("member %s unhealthy %q while cp2 reboots", m.Name, m.Unhealthy)
		}
	}
	if got := restartReserved(t, cli); got != "cp2" {
		t.Errorf("restart reserved by %q, want cp2", got)
	}
}

// The renewal of a control plane that holds the reservation for its reboot goes ahead and leaves
// the reservation as long as it was: a renewal's shorter one never cuts a reboot's short.
func TestRenewalKeepsRebootReservation(t *testing.T) {
	t.Parallel()
	s, cli, _ := memberNode(t, "cp2", "cp3")
	if res, err := agentOf(s).ReserveRestart(context.Background(), "n1"); err != nil || !res.Reserved {
		t.Fatalf("reserve n1's reboot: %+v, %v", res, err)
	}
	if renewed, err := renewLeaves(t, s); err != nil || !renewed {
		t.Fatalf("renewal while n1 holds the reservation: renewed %v, %v", renewed, err)
	}
	if ttl := restartTTL(t, cli); ttl <= etcdRestartTTL {
		t.Errorf("the reservation lasts %v after the renewal, want about %v", ttl, rebootRestartTTL)
	}
}

// A node released once its member is a healthy voter again frees the reservation for the next
// step at once; a node that holds none, or a member still down, leaves it as it is.
func TestReleaseRestart(t *testing.T) {
	t.Parallel()
	s, cli, _ := memberNode(t, "cp2", "cp3")
	a := agentOf(s)
	ctx := context.Background()
	if res, err := a.ReserveRestart(ctx, "cp2"); err != nil || !res.Reserved {
		t.Fatalf("reserve cp2's reboot: %+v, %v", res, err)
	}
	if released, err := a.ReleaseRestart(ctx, "cp3"); err != nil || released {
		t.Errorf("release of cp3, which holds nothing: released %v, %v", released, err)
	}
	if released, err := a.ReleaseRestart(ctx, "cp2"); err != nil || !released {
		t.Errorf("release once cp2 is back: released %v, %v", released, err)
	}
	if got := restartReserved(t, cli); got != "" {
		t.Errorf("restart reserved by %q after the release", got)
	}
	if renewed, err := renewLeaves(t, s); err != nil || !renewed {
		t.Errorf("renewal after cp2's release: renewed %v, %v", renewed, err)
	}
}

// While the rebooted node's member is not back, its reservation stays.
func TestReleaseRestartWaitsForMember(t *testing.T) {
	t.Parallel()
	s, cli, members := memberNode(t, "cp2", "cp3")
	a := agentOf(s)
	ctx := context.Background()
	if res, err := a.ReserveRestart(ctx, "cp2"); err != nil || !res.Reserved {
		t.Fatalf("reserve cp2's reboot: %+v, %v", res, err)
	}
	members["cp2"].Stop()
	stoppedMember(s)
	if released, err := a.ReleaseRestart(ctx, "cp2"); err == nil || !strings.Contains(err.Error(), "waiting for cp2's etcd member to be healthy again") || released {
		t.Errorf("release while cp2's member is down: released %v, %v", released, err)
	}
	if got := restartReserved(t, cli); got != "cp2" {
		t.Errorf("restart reserved by %q, want cp2", got)
	}
}

// A node that never comes back holds the reservation until its lease expires; then the others go
// on.
func TestRestartReservationExpires(t *testing.T) {
	t.Parallel()
	s, cli, _ := memberNode(t, "cp2", "cp3")
	ctx := context.Background()
	if holder, err := cli.Reserve(ctx, etcdRestartKey, "cp2", 2*time.Second); err != nil || holder != "cp2" {
		t.Fatalf("reserve for cp2: %q, %v", holder, err)
	}
	if _, err := agentOf(s).ReserveRestart(ctx, "cp3"); err == nil {
		t.Fatal("cp3 reserved its reboot while cp2 holds the reservation")
	}
	testwait.Eventually(t, "cp2's reservation to expire", func() bool { return restartReserved(t, cli) == "" })
	if res, err := agentOf(s).ReserveRestart(ctx, "cp3"); err != nil || !res.Reserved {
		t.Errorf("reserve cp3's reboot after cp2's expired: %+v, %v", res, err)
	}
}

// Fewer than three voters lose the quorum with any member, and a node that is no etcd member takes
// nothing of it down: neither reserves.
func TestReserveRestartWithoutReservation(t *testing.T) {
	t.Parallel()
	s, cli, _ := memberNode(t, "cp2")
	ctx := context.Background()
	if res, err := agentOf(s).ReserveRestart(ctx, "n1"); err != nil || res.Reserved {
		t.Errorf("reboot of one of two voters: %+v, %v", res, err)
	}
	three, cli3, _ := memberNode(t, "cp2", "cp3")
	if res, err := agentOf(three).ReserveRestart(ctx, "w1"); err != nil || res.Reserved || res.Message != "w1 is no etcd member" {
		t.Errorf("reboot of a node that is no member: %+v, %v", res, err)
	}
	for _, c := range []*etcd.Client{cli, cli3} {
		if got := restartReserved(t, c); got != "" {
			t.Errorf("restart reserved by %q", got)
		}
	}
}
