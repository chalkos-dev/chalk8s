package agent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"path/filepath"
	"sync"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	k8s "github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes"
	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/addons"
	kapply "github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/apply"
	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/etcd"
	kpki "github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/pki"
	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/translate"
	"github.com/chalkos-dev/chalkos-k8s/pkg/rollout"
	"github.com/chalkos-dev/chalkos/pkg/chalkd/renewal"
	"github.com/chalkos-dev/chalkos/pkg/strs"
)

// controlPlaneRenewal renews the control plane's certificates.
func (k *side) controlPlaneRenewal() *renewal.Renewal {
	return renewal.New("Kubernetes control-plane certificates", func(now time.Time) (bool, time.Time, error) {
		// Until the preparation wrote the certificates, as right after boot, there are none to
		// renew; those it writes are new.
		if prepared, err := k.state.Prepared(); err != nil || !prepared {
			return false, time.Time{}, err
		}
		renewAt, first, err := k.state.ControlPlaneRenewAt()
		if errors.Is(err, fs.ErrNotExist) {
			return false, time.Time{}, nil
		}
		if err != nil {
			return false, time.Time{}, err
		}
		// Static pods left on the certificates before the current ones are rendered at once.
		stale, err := k.state.StaticPodsStale()
		if err != nil {
			return false, first.NotAfter, err
		}
		return stale || !now.Before(renewAt), first.NotAfter, nil
	}, k.renewControlPlane)
}

// renewControlPlane renews the control plane's certificates. Once the renewal replaced the
// certificates and the static pods, it hands its restart reservation to releaseRenewal with the
// certificate etcd serves once the kubelet restarted it; not before, so the reservation stays
// while the member still runs on the certificate before. A renewal that fails after it reserved
// leaves its reservation to its lease.
func (k *side) renewControlPlane(ctx context.Context, now time.Time) error {
	var lease int64
	err := k.state.RenewControlPlane(ctx, now, func(ctx context.Context) (err error) {
		lease, err = k.mayRestartEtcd(ctx)
		return err
	})
	if err != nil || lease == 0 {
		return err
	}
	cert, err := readCertificate(filepath.Join(k.state.PKI, kpki.FileEtcdServer))
	if err != nil {
		log.Printf("kubernetes: the restart reservation of the renewal stays until its lease ends: etcd's server certificate %v", err)
		return nil
	}
	k.mu.Lock()
	k.renewal = renewalRestart{lease: lease, cert: cert}
	k.mu.Unlock()
	return nil
}

// A renewal of a control plane's certificates restarts its etcd member, and reserves that restart
// in etcd for etcdRestartTTL: meanwhile the other control planes wait with their renewals and
// reboots, and the rollout's etcd-quorum gate counts the member as unhealthy. The renewal takes the
// reservation while it holds the lock on the certificates, right before it writes them and the
// static pods. After that the kubelet notices the changed manifest within its file check, 20
// seconds by default, and stops etcd within its grace period, 30 seconds by default; five minutes
// leave room for a node that is slow at both, and keep the others waiting no longer than that. A
// rollout's reboot of a control plane takes the same reservation for longer (restart.go). A
// renewal also puts its node's name at etcdRestartMark for etcdRestartTTL, also when its node
// holds the reservation for a reboot already: until the mark is gone, the reboot's completion
// leaves the reservation, as the renewal's restart may still be ahead.
const (
	etcdRestartKey  = "/chalkos/k8s/etcd-restart"
	etcdRestartMark = "/chalkos/k8s/etcd-restart-renewal"
	etcdRestartTTL  = 5 * time.Minute
)

// mayRestartEtcd returns nil once a renewal may restart this node's etcd member: etcd keeps its
// quorum without it, as the rollout's etcd-quorum gate checks before a reboot, and the node
// reserved the restart; with the lease of the renewal's mark, 0 when it reserved nothing.
// Otherwise the renewal fails, and is tried again later. A node that is no member, or whose member
// does not answer at all, as before etcd started after a boot, takes nothing of the quorum down.
func (k *side) mayRestartEtcd(ctx context.Context) (int64, error) {
	cp, err := k.etcdMember()
	if _, ok := errors.AsType[*Refusal](err); ok {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	cli, err := k.dialEtcd(cp.cluster, cp.share)
	if err != nil {
		return 0, fmt.Errorf("waiting for etcd's quorum: %w", err)
	}
	defer cli.Close()
	rctx, cancel := k.etcdRequest(ctx)
	defer cancel()
	members, err := cli.Members(rctx)
	if err != nil {
		// The member may answer and still not list the members, as without a quorum.
		local := k.localEtcd(cp.cluster)
		sctx, cancel := context.WithTimeout(ctx, cmp.Or(cli.StatusTimeout, 3*time.Second))
		defer cancel()
		if _, serr := cli.Status(sctx, local); serr != nil {
			log.Printf("kubernetes: renewing the control plane's certificates although this node's etcd member does not answer: %v", serr)
			return 0, nil
		}
		return 0, fmt.Errorf("waiting for etcd's quorum: %w", err)
	}
	return reserveEtcdRestart(rctx, cli, members, cli.Health(rctx, members), cp.name, etcdRestartTTL, etcdRestartMark)
}

// restartReservations reads and takes etcd's restart reservation; *etcd.Client is one.
type restartReservations interface {
	Reserved(ctx context.Context, key string) (string, error)
	ReserveLease(ctx context.Context, key, value string, ttl time.Duration, mark string) (string, int64, error)
}

// reserveEtcdRestart returns nil once node may restart its etcd member: etcd keeps its quorum
// without it, the members that reserved a restart counted as down, and node reserved its own for
// ttl, with the mark unless that is "" (etcd.Client.ReserveLease). With fewer than three voters
// the quorum goes with any member, so the restart needs no reservation; a reservation that cannot
// be read holds the restart back. The lease is the one granted, 0 when none was, as when node
// holds a longer reservation already and there is no mark.
func reserveEtcdRestart(ctx context.Context, r restartReservations, members []etcd.Member, unhealthy map[uint64]error, node string, ttl time.Duration, mark string) (int64, error) {
	voters := 0
	for _, m := range members {
		if !m.Learner {
			voters++
		}
	}
	restarting := ""
	if voters >= 3 {
		var err error
		if restarting, err = r.Reserved(ctx, etcdRestartKey); err != nil {
			return 0, fmt.Errorf("waiting for etcd's quorum: cannot read etcd's restart reservation: %w", err)
		}
	}
	if retry, message := rollout.KeepsQuorum(rolloutMembers(members, unhealthy, etcd.Member{}, restarting), rollout.QuorumArgs{Node: node, Reboot: true}); retry > 0 {
		return 0, fmt.Errorf("waiting for etcd's quorum: %s", message)
	}
	if voters < 3 {
		return 0, nil
	}
	holder, lease, err := r.ReserveLease(ctx, etcdRestartKey, node, ttl, mark)
	if err != nil {
		return 0, fmt.Errorf("reserve the restart of etcd: %w", err)
	}
	if holder != node {
		return 0, fmt.Errorf("waiting for etcd's quorum: %s holds etcd's restart reservation", cmp.Or(holder, "another control plane"))
	}
	return lease, nil
}

// restartBackoff is the first wait before the control plane's loop starts again after it failed;
// it doubles up to maxRestartBackoff.
const restartBackoff, maxRestartBackoff = 5 * time.Second, time.Minute

// superviseControlPlane runs the control plane's loop and starts it again with backoff when it
// fails, and at once when reloadControlPlane asks for it. Each start reads the materials from STATE, so materials
// delivered since takes effect.
func (k *side) superviseControlPlane(ctx context.Context, applied func(n int), reload <-chan struct{}) {
	backoff := restartBackoff
	for {
		started := time.Now()
		runCtx, cancel := context.WithCancel(ctx)
		result := make(chan error, 1)
		go func() { result <- k.runControlPlaneOnce(runCtx, applied) }()
		var err error
		reloaded := false
		select {
		case err = <-result:
		case <-reload:
			reloaded = true
			cancel()
			<-result
		}
		cancel()
		if ctx.Err() != nil {
			return
		}
		if reloaded {
			log.Print("kubernetes: the node's share or config changed; starting the control plane's loop again")
			backoff = restartBackoff
			continue
		}
		if err == nil {
			return
		}
		// A loop that ran for a while failed afresh rather than again.
		if time.Since(started) > maxRestartBackoff {
			backoff = restartBackoff
		}
		log.Printf("kubernetes: the control plane's loop stopped: %v; starting it again in %v", err, backoff)
		select {
		case <-ctx.Done():
			return
		case <-reload:
			backoff = restartBackoff
			continue
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, maxRestartBackoff)
	}
}

func (k *side) runControlPlaneOnce(ctx context.Context, applied func(n int)) error {
	if err := k.state.CheckPrepared(); err != nil {
		return err
	}
	// A renewal interrupted after it replaced the certificates left the static pods on the ones
	// before; unchanged manifests are not written, so nothing starts again.
	if err := k.state.RefreshStaticPods(); err != nil {
		log.Printf("kubernetes: render the static pods: %v", err)
	}
	share, err := k.state.ReadSecrets()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	wg.Go(func() { k.watchSplit(ctx, share) })
	return k.hooks.ControlPlane(ctx, share, applied)
}

// runControlPlane waits for the local API server, then approves kubelet serving certificates and
// applies the control plane's objects until that succeeds. chalkd's credential exists only in
// memory.
func (k *side) runControlPlane(ctx context.Context, share kpki.Secrets, applied func(n int)) error {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	c, err := k.cluster()
	if err != nil {
		return err
	}
	cred := newCredential(share, time.Now)
	// Issuing once up front fails the loop early on materials that cannot issue.
	if _, err := cred.GetClientCertificate(nil); err != nil {
		return fmt.Errorf("issue chalkd's client certificate: %w", err)
	}
	wg.Go(func() { cred.renew(ctx) })
	cfg, err := cred.restConfig(c.LocalAPIServer())
	if err != nil {
		return err
	}
	return k.serveControlPlane(ctx, c, cfg, applied)
}

// serveControlPlane runs until ctx ends, approving kubelet serving certificates once the API server
// is ready and, apart from that, applying the control plane's objects until that succeeds, so
// objects that fail, such as an Addon document's, do not keep kubelets from their certificates.
func (k *side) serveControlPlane(ctx context.Context, c k8s.Cluster, cfg *rest.Config, applied func(n int)) error {
	// It returns only once ctx ended, which ends the approver too.
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() {
		err := kapply.WaitReady(ctx, cfg)
		switch {
		case err == nil:
			k.hooks.Approve(ctx, c, cfg)
		case ctx.Err() == nil:
			log.Printf("kubernetes: approve kubelet serving certificates: %v", err)
		}
	})
	for {
		n, err := k.applyOnce(ctx, c, cfg)
		if err == nil {
			log.Printf("kubernetes: applied %s", strs.Count(n, "object"))
			applied(n)
			break
		}
		log.Printf("kubernetes: %v; retrying", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
		}
	}
	<-ctx.Done()
	return ctx.Err()
}

// approveServing approves kubelet serving certificates of cluster c, enforces the retired names'
// admission policy and labels the node's own Node until ctx ends.
func (k *side) approveServing(ctx context.Context, c k8s.Cluster, cfg *rest.Config) {
	client, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		log.Printf("kubernetes: approve kubelet serving certificates: %v", err)
		return
	}
	a := &kapply.Approver{Client: client, Cluster: c}
	if n, err := k8s.ReadNode(k.state.NodeFile); err == nil {
		a.Node = n.Name
	} else {
		log.Printf("kubernetes: the node's name for its control-plane label: %v", err)
	}
	a.Run(ctx, 10*time.Second)
}

func (k *side) applyOnce(ctx context.Context, c k8s.Cluster, cfg *rest.Config) (int, error) {
	if err := kapply.WaitReady(ctx, cfg); err != nil {
		return 0, err
	}
	// etcd holds the cluster's data now; from here on an empty data directory is a loss.
	if err := k.state.MarkEtcdInitialised(time.Now()); err != nil {
		return 0, fmt.Errorf("record that etcd is initialised: %w", err)
	}
	objects, err := k.hooks.Objects(c)
	if err != nil {
		return 0, err
	}
	// The retired names' admission policy is not among the objects: the approver applies it from
	// the list as it changes and retries it apart, so a policy that fails holds back no add-on.
	a, err := kapply.NewApplier(cfg)
	if err != nil {
		return 0, err
	}
	if err := a.Apply(ctx, objects); err != nil {
		return 0, err
	}
	return len(objects), nil
}

// objects are chalkos's add-ons for the cluster, then the objects of the node's Addon documents.
func (k *side) objects(c k8s.Cluster) ([]map[string]any, error) {
	objects, err := addons.Render(c)
	if err != nil {
		return nil, fmt.Errorf("render chalkos's add-ons: %w", err)
	}
	docs, err := k.hooks.Addons()
	if err != nil {
		return nil, fmt.Errorf("read the Addon documents: %w", err)
	}
	extra, err := translate.AddonObjects(docs)
	if err != nil {
		return nil, err
	}
	return append(objects, extra...), nil
}

// splitInterval is the time between two comparisons of the node's etcd cluster with the other
// control planes'.
const splitInterval = time.Minute

// watchSplit compares the cluster of the node's etcd member with the ones of the other control
// planes' members until ctx ends, and reports in the node's status when they differ. It changes
// nothing: which cluster's data to keep is the operator's decision. On the same tick it releases
// the restart reservation of a renewal once the restart is over.
func (k *side) watchSplit(ctx context.Context, share kpki.Secrets) {
	for {
		split, err := k.checkSplit(ctx, share)
		// A check that could not tell keeps what the last one found.
		if err == nil {
			msg := ""
			if split != nil {
				msg = split.Error()
			}
			k.mu.Lock()
			changed := k.split != msg
			k.split = msg
			k.mu.Unlock()
			if changed && msg != "" {
				log.Printf("kubernetes: %s", msg)
			}
		}
		k.releaseRenewal(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(splitInterval):
		}
	}
}

// checkSplit asks the node's etcd member and the other control planes' which cluster they belong
// to; the split is nil when they agree.
func (k *side) checkSplit(ctx context.Context, share kpki.Secrets) (*etcd.SplitError, error) {
	c, err := k.cluster()
	if err != nil {
		return nil, err
	}
	ips, err := k.state.ReadNodeIPs()
	if err != nil {
		return nil, err
	}
	others, err := k.hooks.EtcdEndpoints(ctx, c, share, ips)
	if err != nil {
		return nil, err
	}
	cli, err := k.dialEtcd(c, share)
	if err != nil {
		return nil, err
	}
	defer cli.Close()
	rctx, cancel := k.etcdRequest(ctx)
	defer cancel()
	answered, err := cli.OneCluster(rctx, append([]string{k.localEtcd(c)}, others...))
	if split, ok := errors.AsType[*etcd.SplitError](err); ok {
		return split, nil
	}
	if err != nil {
		return nil, err
	}
	if answered[0] != k.localEtcd(c) {
		return nil, errors.New("the node's etcd member did not answer")
	}
	return nil, nil
}
