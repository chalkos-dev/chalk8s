package agent

import (
	"context"
	"log"
	"time"
)

// RestartLock is etcd's restart reservation as chalkctl k8s etcd-restart-lock shows it: its
// holder, empty when no one holds it, since when, and how long it lasts still at most.
type RestartLock struct {
	Holder string    `json:"holder"`
	Since  time.Time `json:"since"`
	TTL    string    `json:"ttl"`
	Lease  string    `json:"lease"`
}

// RestartLock reads etcd's restart reservation through the node's own member, which must be one.
// Since is when its lease was granted, as a holder that reserves again moves it to a new lease.
func (a *Agent) RestartLock(ctx context.Context) (RestartLock, error) {
	k := a.k
	cp, err := k.etcdMember()
	if err != nil {
		return RestartLock{}, err
	}
	cli, err := k.dialEtcd(cp.cluster, cp.share)
	if err != nil {
		return RestartLock{}, err
	}
	defer cli.Close()
	ctx, cancel := k.etcdRequest(ctx)
	defer cancel()
	r, err := cli.Reservation(ctx, etcdRestartKey)
	if err != nil || r.Holder == "" {
		return RestartLock{}, err
	}
	return RestartLock{
		Holder: r.Holder,
		Since:  time.Now().Add(r.TTL - r.Granted).UTC().Truncate(time.Second),
		TTL:    r.TTL.String(),
		Lease:  r.Granted.String(),
	}, nil
}

// RestartUnlock deletes etcd's restart reservation whoever holds it, as after a node that holds it
// was lost, and returns the holder it deleted, empty when no one held it. The node's own member
// must be one; the holder need not answer.
func (a *Agent) RestartUnlock(ctx context.Context) (string, error) {
	k := a.k
	cp, err := k.etcdMember()
	if err != nil {
		return "", err
	}
	cli, err := k.dialEtcd(cp.cluster, cp.share)
	if err != nil {
		return "", err
	}
	defer cli.Close()
	ctx, cancel := k.etcdRequest(ctx)
	defer cancel()
	holder, err := cli.Unreserve(ctx, etcdRestartKey)
	if holder != "" {
		log.Printf("kubernetes: deleted etcd's restart reservation of %s", holder)
	}
	return holder, err
}
