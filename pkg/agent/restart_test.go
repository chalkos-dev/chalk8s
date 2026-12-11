package agent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/etcd"
	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/etcd/etcdtest"
	kpki "github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/pki"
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

// servedCertificate is the certificate the node's etcd member serves.
func servedCertificate(t *testing.T, s *testNode) *x509.Certificate {
	t.Helper()
	u, err := url.Parse(s.k.o.LocalEtcd)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := tls.Dial("tcp", u.Host, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates[0]
}

// restartedOnRenewal makes the node's etcd member serve the certificate the renewal wrote, as
// once the kubelet started it again: the renewal's certificate becomes the one the test member
// serves.
func restartedOnRenewal(t *testing.T, s *testNode) {
	t.Helper()
	cert := servedCertificate(t, s)
	s.k.mu.Lock()
	defer s.k.mu.Unlock()
	if s.k.renewal.lease == 0 {
		t.Fatal("no renewal's restart to release")
	}
	s.k.renewal.cert = cert
}

// restartMarked is the holder of the mark of a renewal's restart.
func restartMarked(t *testing.T, cli *etcd.Client) string {
	t.Helper()
	holder, err := cli.Reserved(context.Background(), etcdRestartMark)
	if err != nil {
		t.Fatal(err)
	}
	return holder
}

// A renewal hands its reservation to the watcher only once it wrote the certificates: a tick
// between the reservation and the write, while the member still serves the certificate on disk
// and is a healthy voter, leaves the reservation.
func TestRenewalReleasesNothingBeforeItWrites(t *testing.T) {
	t.Parallel()
	s, cli, _ := memberNode(t, "cp2", "cp3")
	ctx := context.Background()
	// The member serves the certificate on disk, as before any renewal.
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: servedCertificate(t, s).Raw})
	if err := os.WriteFile(filepath.Join(s.k.state.PKI, kpki.FileEtcdServer), cert, 0o600); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("stopped before the write")
	err := s.k.state.RenewControlPlane(ctx, time.Now(), func(ctx context.Context) error {
		if lease, err := s.k.mayRestartEtcd(ctx); err != nil || lease == 0 {
			t.Fatalf("reserve the renewal's restart: %d, %v", lease, err)
		}
		s.k.releaseRenewal(ctx)
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("renewal: %v", err)
	}
	if got := restartReserved(t, cli); got != "n1" {
		t.Errorf("restart reserved by %q after a tick before the write, want n1", got)
	}
	if got := restartMarked(t, cli); got != "n1" {
		t.Errorf("restart marked by %q after a tick before the write, want n1", got)
	}
}

// A reboot's completion leaves the reservation while a renewal of the same node marked a restart
// that may still be ahead, whether the renewal or the reboot reserved first, and releases it
// once the renewal's watcher saw the member restarted on the renewed certificate.
func TestReleaseRestartWaitsForRenewal(t *testing.T) {
	t.Parallel()
	for _, rebootFirst := range []bool{false, true} {
		s, cli, _ := memberNode(t, "cp2", "cp3")
		a := agentOf(s)
		ctx := context.Background()
		if rebootFirst {
			if res, err := a.ReserveRestart(ctx, "n1"); err != nil || !res.Reserved {
				t.Fatalf("reserve n1's reboot: %+v, %v", res, err)
			}
		}
		if renewed, err := renewLeaves(t, s); err != nil || !renewed {
			t.Fatalf("renewal: renewed %v, %v", renewed, err)
		}
		if !rebootFirst {
			if res, err := a.ReserveRestart(ctx, "n1"); err != nil || !res.Reserved {
				t.Fatalf("reserve n1's reboot: %+v, %v", res, err)
			}
		}
		if released, err := a.ReleaseRestart(ctx, "n1"); err == nil || !strings.Contains(err.Error(), "waiting for the renewal of n1's certificates") || released {
			t.Errorf("reboot first %v: completion while the renewal's restart is ahead: released %v, %v", rebootFirst, released, err)
		}
		if got := restartReserved(t, cli); got != "n1" {
			t.Errorf("reboot first %v: restart reserved by %q, want n1", rebootFirst, got)
		}
		restartedOnRenewal(t, s)
		s.k.releaseRenewal(ctx)
		if got := restartMarked(t, cli); got != "" {
			t.Errorf("reboot first %v: restart marked by %q once etcd restarted", rebootFirst, got)
		}
		if released, err := a.ReleaseRestart(ctx, "n1"); err != nil || !released {
			t.Errorf("reboot first %v: completion once the renewal's restart is over: released %v, %v", rebootFirst, released, err)
		}
	}
}

// A renewal releases its reservation once its member restarted on the renewed certificate and is
// a healthy voter, before the lease ends.
func TestRenewalReleasesReservation(t *testing.T) {
	t.Parallel()
	s, cli, _ := memberNode(t, "cp2", "cp3")
	ctx := context.Background()
	if renewed, err := renewLeaves(t, s); err != nil || !renewed {
		t.Fatalf("renewal: renewed %v, %v", renewed, err)
	}
	// etcd still serves the certificate before the renewal: it has not restarted yet.
	s.k.releaseRenewal(ctx)
	if got := restartReserved(t, cli); got != "n1" {
		t.Fatalf("restart reserved by %q before etcd restarted, want n1", got)
	}
	restartedOnRenewal(t, s)
	s.k.releaseRenewal(ctx)
	if got := restartReserved(t, cli); got != "" {
		t.Errorf("restart reserved by %q once etcd restarted", got)
	}
	if got := restartMarked(t, cli); got != "" {
		t.Errorf("restart marked by %q once etcd restarted", got)
	}
	if s.k.renewal.lease != 0 {
		t.Error("the renewal's lease is still to be released")
	}
}

// While the node's member does not answer, the reservation stays.
func TestRenewalKeepsReservationWhileUnhealthy(t *testing.T) {
	t.Parallel()
	s, _, members := memberNode(t, "cp2", "cp3")
	if renewed, err := renewLeaves(t, s); err != nil || !renewed {
		t.Fatalf("renewal: renewed %v, %v", renewed, err)
	}
	restartedOnRenewal(t, s)
	members["n1"].Stop()
	noEtcd(s.k)
	s.k.releaseRenewal(context.Background())
	share, err := s.k.state.ReadSecrets()
	if err != nil {
		t.Fatal(err)
	}
	cp2, err := etcd.Dial([]string{members["cp2"].ClientURL}, etcdtest.ClientTLS(t, *share.EtcdCA))
	if err != nil {
		t.Fatal(err)
	}
	defer cp2.Close()
	if got := restartReserved(t, cp2); got != "n1" {
		t.Errorf("restart reserved by %q while n1's member is down, want n1", got)
	}
	if s.k.renewal.lease == 0 {
		t.Error("the renewal gave up releasing its reservation")
	}
}

// A reservation a reboot took in the node's name stays until etcd-restart-release, whether the
// reboot took it after the renewal or before.
func TestRenewalLeavesRebootReservation(t *testing.T) {
	t.Parallel()
	for _, rebootFirst := range []bool{false, true} {
		s, cli, _ := memberNode(t, "cp2", "cp3")
		a := agentOf(s)
		ctx := context.Background()
		if rebootFirst {
			if res, err := a.ReserveRestart(ctx, "n1"); err != nil || !res.Reserved {
				t.Fatalf("reserve n1's reboot: %+v, %v", res, err)
			}
		}
		if renewed, err := renewLeaves(t, s); err != nil || !renewed {
			t.Fatalf("renewal: renewed %v, %v", renewed, err)
		}
		if r, err := cli.Reservation(ctx, etcdRestartKey); err != nil || rebootFirst && r.Lease == s.k.renewal.lease {
			t.Errorf("the renewal took the reboot's reservation for its own: %+v, %v", r, err)
		}
		if !rebootFirst {
			if res, err := a.ReserveRestart(ctx, "n1"); err != nil || !res.Reserved {
				t.Fatalf("reserve n1's reboot: %+v, %v", res, err)
			}
		}
		restartedOnRenewal(t, s)
		s.k.releaseRenewal(ctx)
		if got := restartReserved(t, cli); got != "n1" {
			t.Errorf("reboot first %v: restart reserved by %q after the renewal's release, want the reboot's n1", rebootFirst, got)
		}
		if ttl := restartTTL(t, cli); ttl <= etcdRestartTTL {
			t.Errorf("reboot first %v: the reboot's reservation lasts %v", rebootFirst, ttl)
		}
	}
}
