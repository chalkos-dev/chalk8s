package agent

import (
	"context"
	"testing"
	"time"

	k8s "github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes"
)

// An operator sees who holds etcd's restart reservation, since when and for how long, and deletes
// it whoever holds it, also when the holder is gone.
func TestRestartLock(t *testing.T) {
	t.Parallel()
	s, cli, members := memberNode(t, "cp2", "cp3")
	a := agentOf(s)
	ctx := context.Background()
	if l, err := a.RestartLock(ctx); err != nil || l != (RestartLock{}) {
		t.Errorf("RestartLock() of none = %+v, %v", l, err)
	}
	before := time.Now().Add(-time.Second)
	if res, err := a.ReserveRestart(ctx, "cp2"); err != nil || !res.Reserved {
		t.Fatalf("reserve cp2's reboot: %+v, %v", res, err)
	}
	// cp2 never comes back.
	members["cp2"].Stop()
	l, err := a.RestartLock(ctx)
	if err != nil || l.Holder != "cp2" || l.Lease != "30m0s" || l.Since.Before(before.Truncate(time.Second)) || l.Since.After(time.Now()) {
		t.Errorf("RestartLock() = %+v, %v; want cp2's of 30m0s since about now", l, err)
	}
	if ttl, err := time.ParseDuration(l.TTL); err != nil || ttl <= 29*time.Minute || ttl > rebootRestartTTL {
		t.Errorf("RestartLock() TTL %q, %v", l.TTL, err)
	}
	if holder, err := a.RestartUnlock(ctx); err != nil || holder != "cp2" {
		t.Errorf("RestartUnlock() = %q, %v; want cp2", holder, err)
	}
	if got := restartReserved(t, cli); got != "" {
		t.Errorf("restart reserved by %q after the unlock", got)
	}
	if holder, err := a.RestartUnlock(ctx); err != nil || holder != "" {
		t.Errorf("RestartUnlock() of none = %q, %v", holder, err)
	}
}

// A node that is no etcd member refuses, as etcd-members does.
func TestRestartLockOfWorker(t *testing.T) {
	t.Parallel()
	a := agentOf(kubernetesNode(t, k8s.KindWorker, true))
	if _, err := a.RestartLock(context.Background()); !refused(err, ReasonNotControlPlane) {
		t.Errorf("RestartLock() on a worker: %v", err)
	}
	if _, err := a.RestartUnlock(context.Background()); !refused(err, ReasonNotControlPlane) {
		t.Errorf("RestartUnlock() on a worker: %v", err)
	}
}
