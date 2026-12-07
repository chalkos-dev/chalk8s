package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	k8s "github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes"
	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/etcd"
	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/etcd/etcdtest"
	"github.com/chalkos-dev/chalkos/pkg/pki"
	"github.com/chalkos-dev/chalkos/pkg/poll"
)

// etcdRetry is how long the tests wait before they ask etcd again to remove a member it refuses
// to remove for now.
const etcdRetry = 50 * time.Millisecond

// addMember starts a member of the name and makes it a voter of the cluster cli reaches.
func addMember(t *testing.T, cli *etcd.Client, ca pki.CertKey, name string) *etcdtest.Member {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	peerURL := etcdtest.PeerURL(t)
	var added etcd.Member
	var initial string
	// etcd adds no member while one it just promoted is not yet in touch with the others.
	err := poll.UntilDone(ctx, "the learner", 100*time.Millisecond, func(ctx context.Context) (err error) {
		added, initial, err = cli.AddLearner(ctx, name, peerURL)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	m := etcdtest.StartExisting(t, ca, name, peerURL, initial)
	if err := cli.Promote(ctx, added.ID, 100*time.Millisecond, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return m
}

// liveEtcdTimeout is how long a health check waits for each etcd member; a check of a stopped
// member waits it out. The members run in the test's process, beside the other tests, and on a
// busy machine one may take more than the three seconds of a node to answer the check's new
// connection.
const liveEtcdTimeout = 10 * time.Second

// silentEtcdTimeout bounds the requests to etcd where the node's own member does not answer.
// Every leave waits it out for that member, but it bounds the requests to the other members too,
// which on a busy machine take seconds to answer or to commit a member's removal.
const silentEtcdTimeout = 10 * time.Second

// closedAfterWriting returns a channel that receives once a file opened for writing at path is
// closed, or the error that ends the wait. A try for the lock on the control plane's certificates
// opens the lock file for writing and closes it again while another holds the lock.
func closedAfterWriting(t *testing.T, path string) <-chan error {
	t.Helper()
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(fd), "inotify")
	t.Cleanup(func() { f.Close() })
	if _, err := unix.InotifyAddWatch(fd, path, unix.IN_CLOSE_WRITE); err != nil {
		t.Fatal(err)
	}
	closed := make(chan error, 1)
	go func() {
		_, err := f.Read(make([]byte, unix.SizeofInotifyEvent+unix.NAME_MAX+1))
		closed <- err
	}()
	return closed
}

// memberNode is the bootstrapped control-plane node n1, whose etcd member runs with the
// members named in others. The members listen on free ports, so the tests that use it run in
// parallel; their health checks wait as long as the members on a busy machine take.
func memberNode(t *testing.T, others ...string) (*testNode, *etcd.Client, map[string]*etcdtest.Member) {
	t.Helper()
	s := kubernetesNode(t, k8s.KindControlPlane, true)
	k := s.k
	p := k.state
	share, err := p.ReadSecrets()
	if err != nil {
		t.Fatal(err)
	}
	n1 := etcdtest.StartNew(t, *share.EtcdCA, "n1")
	members := map[string]*etcdtest.Member{"n1": n1}
	cli, err := etcd.Dial([]string{n1.ClientURL}, etcdtest.ClientTLS(t, *share.EtcdCA))
	if err != nil {
		t.Fatal(err)
	}
	cli.RetryInterval = etcdRetry
	t.Cleanup(func() { cli.Close() })
	for _, name := range others {
		members[name] = addMember(t, cli, *share.EtcdCA, name)
	}
	k.o.LocalEtcd = n1.ClientURL
	k.timing.EtcdRetry = etcdRetry
	k.timing.EtcdStatusTimeout = liveEtcdTimeout
	k.hooks.EtcdStopped = func(context.Context, k8s.Cluster) error { return nil }
	ips, err := p.ReadNodeIPs()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.WritePin(ips); err != nil {
		t.Fatal(err)
	}
	write(t, p.BootstrappedMarker(), "")
	write(t, p.EtcdInitialisedMarker(), "")
	write(t, filepath.Join(p.EtcdData, "member", "snap", "db"), "")
	if err := p.RenderStaticPods(); err != nil {
		t.Fatal(err)
	}
	return s, cli, members
}
