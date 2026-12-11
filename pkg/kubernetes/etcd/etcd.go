// Package etcd manages the etcd membership of chalkos control-plane nodes: it lists the members
// and their health, adds a node as a learner and promotes it, and removes members only while the
// voters left keep a quorum, handing etcd's leadership to another voter first. It also finds the
// members from etcd's mirror pods, and counts the values the API server encrypted by their key.
package etcd

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"
	"go.uber.org/zap"

	"github.com/chalkos-dev/chalkos/pkg/poll"
)

// Member is an etcd member.
type Member struct {
	ID uint64
	// Name is the node's name; empty while a member that was added has not started.
	Name       string
	PeerURLs   []string
	ClientURLs []string
	Learner    bool
}

func (m Member) String() string {
	if m.Name == "" {
		return fmt.Sprintf("%x (not started, %s)", m.ID, strings.Join(m.PeerURLs, ","))
	}
	return m.Name
}

func member(m *etcdserverpb.Member) Member {
	return Member{ID: m.ID, Name: m.Name, PeerURLs: m.PeerURLs, ClientURLs: m.ClientURLs, Learner: m.IsLearner}
}

// Client is an etcd client with the timeouts of chalkos's membership calls.
type Client struct {
	*clientv3.Client
	// StatusTimeout is how long Health and Leader, also Remove's, wait for each member's status.
	// Zero means three seconds.
	StatusTimeout time.Duration
	// RetryInterval is how long Remove waits before it asks again while etcd refuses to change its
	// members for now. Zero means a second.
	RetryInterval time.Duration
	// MoveLeaderTimeout is how long HandOff, also Remove's, waits for another member to take over
	// etcd's leadership. Zero means five seconds.
	MoveLeaderTimeout time.Duration
	// Logf, when set, logs what Remove does beside the removal: the leadership it handed off, or
	// why it could not.
	Logf func(format string, args ...any)

	// tlsConfig is the TLS configuration Dial connected with, with which HandOff reaches the
	// leader.
	tlsConfig *tls.Config
}

// Dial connects to etcd at the endpoints with the TLS configuration. While requests or streams
// are open, the client pings a connection that has been quiet for 10 seconds and drops it when
// the ping goes unanswered, so a connection that stays open but no longer answers does not block
// them until their contexts end. etcd accepts a ping every 5 seconds, and closes connections
// pinged while nothing is open on them, so idle ones are not pinged.
func Dial(endpoints []string, tlsConfig *tls.Config) (*Client, error) {
	cli, err := clientv3.New(clientv3.Config{
		Endpoints:            endpoints,
		TLS:                  tlsConfig,
		DialTimeout:          5 * time.Second,
		DialKeepAliveTime:    10 * time.Second,
		DialKeepAliveTimeout: 5 * time.Second,
		Logger:               zap.NewNop(),
	})
	if err != nil {
		return nil, err
	}
	return &Client{Client: cli, tlsConfig: tlsConfig}, nil
}

// Members lists the members as a quorum of the cluster agrees on them.
func (cli *Client) Members(ctx context.Context) ([]Member, error) {
	resp, err := cli.MemberList(ctx)
	if err != nil {
		return nil, fmt.Errorf("list etcd's members: %w", err)
	}
	members := make([]Member, len(resp.Members))
	for i, m := range resp.Members {
		members[i] = member(m)
	}
	slices.SortFunc(members, func(a, b Member) int { return strings.Compare(a.Name, b.Name) })
	return members, nil
}

// Health asks each member for its status at its client URLs and returns why each one that did
// not answer is unhealthy. A member that has not started has no client URLs.
func (cli *Client) Health(ctx context.Context, members []Member) map[uint64]error {
	errs := make([]error, len(members))
	var wg sync.WaitGroup
	for i, m := range members {
		wg.Go(func() { errs[i] = cli.status(ctx, m) })
	}
	wg.Wait()
	unhealthy := map[uint64]error{}
	for i, m := range members {
		if errs[i] != nil {
			unhealthy[m.ID] = errs[i]
		}
	}
	return unhealthy
}

func (cli *Client) status(ctx context.Context, m Member) error {
	if len(m.ClientURLs) == 0 {
		return errors.New("not started")
	}
	timeout := cmp.Or(cli.StatusTimeout, 3*time.Second)
	var err error
	for _, url := range m.ClientURLs {
		sctx, cancel := context.WithTimeout(ctx, timeout)
		_, err = cli.Status(sctx, url)
		cancel()
		if err == nil {
			return nil
		}
	}
	return err
}

// Leader returns the member that leads etcd, as the first of the members that unhealthy does not
// name tells at its client URLs.
func (cli *Client) Leader(ctx context.Context, members []Member, unhealthy map[uint64]error) (Member, error) {
	timeout := cmp.Or(cli.StatusTimeout, 3*time.Second)
	var errs []error
	for _, m := range members {
		if unhealthy[m.ID] != nil {
			continue
		}
		for _, url := range m.ClientURLs {
			sctx, cancel := context.WithTimeout(ctx, timeout)
			st, err := cli.Status(sctx, url)
			cancel()
			switch {
			case err != nil:
				errs = append(errs, fmt.Errorf("%s: %w", url, err))
				continue
			case st.Leader == 0:
				errs = append(errs, fmt.Errorf("%s: etcd has no leader", url))
				continue
			}
			if i := slices.IndexFunc(members, func(l Member) bool { return l.ID == st.Leader }); i >= 0 {
				return members[i], nil
			}
			return Member{}, fmt.Errorf("etcd at %s names the leader %x, which is not one of its members", url, st.Leader)
		}
	}
	if len(errs) == 0 {
		return Member{}, errors.New("no healthy etcd member to ask for its leader")
	}
	return Member{}, fmt.Errorf("no etcd member tells its leader: %w", errors.Join(errs...))
}

// HandOff moves etcd's leadership off the member with the ID when it leads, so that its removal
// causes no election: to the healthy voter named leader, or, when leader is empty or names none,
// to the first healthy voter by name among the others, as unhealthy tells their health. members
// are in name order, as Members returns them. It returns the member that took over, or a zero
// Member when the member does not lead. Only the leader moves its leadership, so HandOff asks it
// at its client URLs.
func (cli *Client) HandOff(ctx context.Context, members []Member, unhealthy map[uint64]error, id uint64, leader string) (Member, error) {
	current, err := cli.Leader(ctx, members, unhealthy)
	if err != nil {
		return Member{}, err
	}
	return cli.handOff(ctx, members, unhealthy, current, id, leader)
}

// handOff is HandOff once it knows the member that leads, current.
func (cli *Client) handOff(ctx context.Context, members []Member, unhealthy map[uint64]error, current Member, id uint64, leader string) (Member, error) {
	if current.ID != id {
		return Member{}, nil
	}
	healthyVoter := func(m Member) bool { return m.ID != id && !m.Learner && m.Name != "" && unhealthy[m.ID] == nil }
	i := -1
	if leader != "" {
		i = slices.IndexFunc(members, func(m Member) bool { return m.Name == leader && healthyVoter(m) })
	}
	if i < 0 {
		i = slices.IndexFunc(members, healthyVoter)
	}
	if i < 0 {
		return Member{}, fmt.Errorf("etcd has no other healthy voter to take over the leadership of %s", current)
	}
	to := members[i]
	lc, err := Dial(current.ClientURLs, cli.tlsConfig)
	if err != nil {
		return Member{}, err
	}
	defer lc.Close()
	mctx, cancel := context.WithTimeout(ctx, cmp.Or(cli.MoveLeaderTimeout, 5*time.Second))
	defer cancel()
	if _, err := lc.MoveLeader(mctx, to.ID); err != nil {
		return Member{}, fmt.Errorf("move etcd's leadership from %s to %s: %w", current, to, err)
	}
	return to, nil
}

// logf logs with Logf, when set.
func (cli *Client) logf(format string, args ...any) {
	if cli.Logf != nil {
		cli.Logf(format, args...)
	}
}

// StaleMemberError means etcd has a member of the node's name, or one at its peer URL, that the
// node did not add in an earlier attempt it remembers: a node that was reinstalled without
// leaving etcd. It is never removed automatically.
type StaleMemberError struct {
	Member Member
}

func (e *StaleMemberError) Error() string {
	return fmt.Sprintf("etcd has a member %s already", e.Member)
}

// Own finds the member of the node of the name, reached at peerURL. With resume the node
// remembers adding itself before, so a member of its name, or one at its peer URL that has not
// started, is its own. Without resume, or when the name and peer URL do not belong together,
// such a member is stale. ok is false when no member is the node's.
//
// Own is strict on purpose: a node that joins must not take over a member it cannot prove is its
// own.
func Own(members []Member, name, peerURL string, resume bool) (m Member, ok bool, err error) {
	for _, m := range members {
		atPeerURL := slices.Contains(m.PeerURLs, peerURL)
		if m.Name != name && !atPeerURL {
			continue
		}
		if !resume || (m.Name != name && m.Name != "") || !atPeerURL {
			return Member{}, false, &StaleMemberError{Member: m}
		}
		return m, true, nil
	}
	return Member{}, false, nil
}

// Self finds a joined node's own member: the one named name or, as a learner that never started
// has none, a nameless one at peerURL. An empty peerURL finds it by name alone. Unlike Own, it
// reports no stale member.
func Self(members []Member, name, peerURL string) (Member, bool) {
	for _, m := range members {
		if m.Name == name || (m.Name == "" && peerURL != "" && slices.Contains(m.PeerURLs, peerURL)) {
			return m, true
		}
	}
	return Member{}, false
}

// AddLearner adds the node of the name, reached at peerURL, as a learner. It returns the node's
// member and the initial cluster its etcd starts with.
func (cli *Client) AddLearner(ctx context.Context, name, peerURL string) (Member, string, error) {
	resp, err := cli.MemberAddAsLearner(ctx, []string{peerURL})
	if err != nil {
		return Member{}, "", fmt.Errorf("add this node to etcd as a learner: %w", err)
	}
	added := member(resp.Member)
	all := make([]Member, len(resp.Members))
	for i, m := range resp.Members {
		all[i] = member(m)
	}
	return added, InitialCluster(all, added.ID, name), nil
}

// InitialCluster is etcd's --initial-cluster for the member with the ID and name joining the
// members: every member's name and peer URLs.
func InitialCluster(members []Member, id uint64, name string) string {
	var entries []string
	for _, m := range members {
		n := m.Name
		if m.ID == id {
			n = name
		}
		for _, u := range m.PeerURLs {
			entries = append(entries, n+"="+u)
		}
	}
	slices.Sort(entries)
	return strings.Join(entries, ",")
}

// ErrMemberRemoved means the member is no longer one of etcd's.
var ErrMemberRemoved = errors.New("the member was removed")

// Promote makes the learner a voter once it caught up with the leader, trying again every
// interval while etcd says it has not. Each request ends after timeout. A member that is a voter
// already is left as it is.
func (cli *Client) Promote(ctx context.Context, id uint64, interval, timeout time.Duration) error {
	err := poll.UntilDone(ctx, "", interval, func(ctx context.Context) error {
		pctx, cancel := context.WithTimeout(ctx, timeout)
		_, err := cli.MemberPromote(pctx, id)
		cancel()
		switch {
		case err == nil, errors.Is(err, rpctypes.ErrMemberNotLearner):
			return nil
		case errors.Is(err, rpctypes.ErrMemberNotFound):
			return poll.Permanent{Err: ErrMemberRemoved}
		case !errors.Is(err, rpctypes.ErrMemberLearnerNotReady):
			return poll.Permanent{Err: err}
		}
		return errors.New("it did not catch up with the leader")
	})
	if err != nil {
		return fmt.Errorf("promote the learner %x: %w", id, err)
	}
	return nil
}

// CheckQuorum refuses removing the member with the ID when the voters left would have fewer
// healthy members than their quorum. Removing a learner never changes the quorum.
func CheckQuorum(members []Member, unhealthy map[uint64]error, id uint64) error {
	i := slices.IndexFunc(members, func(m Member) bool { return m.ID == id })
	if i < 0 {
		return fmt.Errorf("etcd has no member %x", id)
	}
	if members[i].Learner {
		return nil
	}
	voters, healthy := 0, 0
	for _, m := range members {
		if m.Learner || m.ID == id {
			continue
		}
		voters++
		if unhealthy[m.ID] == nil {
			healthy++
		}
	}
	if voters == 0 {
		return fmt.Errorf("%s is etcd's last voter", members[i])
	}
	if quorum := voters/2 + 1; healthy < quorum {
		return &QuorumError{Member: members[i], Voters: voters, Healthy: healthy, Quorum: quorum}
	}
	return nil
}

// QuorumError means the voters left after removing a member would have fewer healthy members
// than their quorum.
type QuorumError struct {
	Member                  Member
	Voters, Healthy, Quorum int
}

func (e *QuorumError) Error() string {
	voters := "voters"
	if e.Voters == 1 {
		voters = "voter"
	}
	return fmt.Sprintf("without %s etcd has %d %s, %d healthy, fewer than the %d a quorum needs", e.Member, e.Voters, voters, e.Healthy, e.Quorum)
}

// Remove removes the member with the ID, unless the voters left would lose their quorum and force
// is not set. A member that leads hands its leadership to another healthy voter first, the one
// leader names when it can, as HandOff does; when that fails, Logf tells, and the removal goes
// ahead. The hand-off takes at most a third of the time left before ctx's deadline, so that it
// leaves the removal most of it.
func (cli *Client) Remove(ctx context.Context, id uint64, force bool, leader string) error {
	members, err := cli.Members(ctx)
	if err != nil {
		return err
	}
	unhealthy := cli.Health(ctx, members)
	err = CheckQuorum(members, unhealthy, id)
	if _, ok := errors.AsType[*QuorumError](err); err != nil && !(force && ok) {
		return err
	}
	removed := members[slices.IndexFunc(members, func(m Member) bool { return m.ID == id })]
	// Removing the leader leaves etcd without one until the others elect another, which stalls
	// every write meanwhile; another voter takes over first.
	cli.handOffBefore(ctx, members, unhealthy, removed, leader)
	// etcd refuses to change its members while one it counts on has been in touch only briefly,
	// as after it started or joined.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	retry := cmp.Or(cli.RetryInterval, time.Second)
	err = poll.UntilDone(ctx, "", retry, func(ctx context.Context) error {
		_, err := cli.MemberRemove(ctx, id)
		if err != nil && !errors.Is(err, rpctypes.ErrUnhealthy) {
			return poll.Permanent{Err: err}
		}
		return err
	})
	if err != nil {
		return fmt.Errorf("remove the member %s: %w", removed, err)
	}
	return nil
}

// handOffBefore hands the leadership of removed off as Remove does, and logs how that went.
func (cli *Client) handOffBefore(ctx context.Context, members []Member, unhealthy map[uint64]error, removed Member, leader string) {
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Until(deadline)/3)
		defer cancel()
	}
	current, err := cli.Leader(ctx, members, unhealthy)
	if err != nil {
		cli.logf("could not find etcd's leader before removing the member %s, which may lead: %v", removed, err)
		return
	}
	switch to, err := cli.handOff(ctx, members, unhealthy, current, removed.ID, leader); {
	case err != nil:
		cli.logf("could not move etcd's leadership off the member %s, which is removed: %v", removed, err)
	case to.ID != 0 && leader != "" && to.Name != leader:
		cli.logf("moved etcd's leadership from the member %s to %s before its removal; %s is no healthy voter", removed, to, leader)
	case to.ID != 0:
		cli.logf("moved etcd's leadership from the member %s to %s before its removal", removed, to)
	}
}

// Find returns the member with the name or, given in hex with or without leading zeros, the ID.
func Find(members []Member, nameOrID string) (Member, error) {
	id, idErr := strconv.ParseUint(nameOrID, 16, 64)
	for _, m := range members {
		if m.Name == nameOrID || idErr == nil && m.ID == id {
			return m, nil
		}
	}
	return Member{}, fmt.Errorf("etcd has no member %s", nameOrID)
}

// SplitError means endpoints belong to different etcd clusters: two nodes were bootstrapped
// separately.
type SplitError struct {
	// IDs are the cluster IDs of the endpoints.
	IDs map[string]uint64
}

func (e *SplitError) Error() string {
	var ids []string
	for endpoint, id := range e.IDs {
		ids = append(ids, fmt.Sprintf("%x at %s", id, endpoint))
	}
	slices.Sort(ids)
	return fmt.Sprintf("the endpoints belong to different etcd clusters (%s); two nodes were bootstrapped separately", strings.Join(ids, ", "))
}

// OneCluster asks each endpoint which cluster it belongs to and returns the ones that answered,
// in the order given. It fails with a *SplitError when they belong to different clusters, and
// when none answered before ctx ended.
func (cli *Client) OneCluster(ctx context.Context, endpoints []string) ([]string, error) {
	ids := make([]uint64, len(endpoints))
	errs := make([]error, len(endpoints))
	var wg sync.WaitGroup
	for i, endpoint := range endpoints {
		wg.Go(func() {
			resp, err := cli.Status(ctx, endpoint)
			if err != nil {
				errs[i] = fmt.Errorf("%s: %w", endpoint, err)
				return
			}
			ids[i] = resp.Header.ClusterId
		})
	}
	wg.Wait()
	var answered []string
	byEndpoint := map[string]uint64{}
	for i, endpoint := range endpoints {
		if errs[i] == nil {
			answered = append(answered, endpoint)
			byEndpoint[endpoint] = ids[i]
		}
	}
	if len(answered) == 0 {
		return nil, fmt.Errorf("no etcd endpoint answered: %w", errors.Join(errs...))
	}
	for _, id := range byEndpoint {
		if id != byEndpoint[answered[0]] {
			return nil, &SplitError{IDs: byEndpoint}
		}
	}
	return answered, nil
}

// Local returns the member that answers at the endpoint, such as a node's own, and the members it
// lists.
func (cli *Client) Local(ctx context.Context, endpoint string) (Member, []Member, error) {
	st, err := cli.Status(ctx, endpoint)
	if err != nil {
		return Member{}, nil, fmt.Errorf("ask etcd at %s for its member: %w", endpoint, err)
	}
	members, err := cli.Members(ctx)
	if err != nil {
		return Member{}, nil, err
	}
	for _, m := range members {
		if m.ID == st.Header.MemberId {
			return m, members, nil
		}
	}
	return Member{}, nil, fmt.Errorf("etcd at %s answers as the member %x, which is not one of its members", endpoint, st.Header.MemberId)
}

// Reserve puts value at key for ttl unless another value is there, and returns the value at key
// after: value when the reservation is the caller's. Reserving again while the value is still
// there renews the reservation for ttl from now, unless it lasts longer already: a short
// reservation never cuts a long one of the same holder short.
func (cli *Client) Reserve(ctx context.Context, key, value string, ttl time.Duration) (string, error) {
	holder, _, err := cli.ReserveLease(ctx, key, value, ttl, "")
	return holder, err
}

// ReserveLease is Reserve, and also returns the lease it granted, 0 when it granted none: when
// another value holds the key, or the caller's reservation lasts longer already and there is no
// mark. A mark, unless "", is a key ReserveLease also puts value at on the lease it grants, for
// ttl, whenever the reservation is the caller's after, also when the reservation keeps its longer
// lease: it records that the caller reserved for ttl within a reservation of its own. The write
// takes place only while the reservation is as ReserveLease read it, so a reservation that
// changed meanwhile, as when the same holder reserved for longer, is read again.
func (cli *Client) ReserveLease(ctx context.Context, key, value string, ttl time.Duration, mark string) (string, int64, error) {
	for {
		r, err := cli.Reservation(ctx, key)
		switch {
		case err != nil:
			return "", 0, err
		case r.Holder != "" && r.Holder != value:
			return r.Holder, 0, nil
		}
		keep := r.Holder == value && r.TTL >= ttl
		if keep && mark == "" {
			return value, 0, nil
		}
		lease, err := cli.Grant(ctx, int64(ttl/time.Second))
		if err != nil {
			return "", 0, err
		}
		var puts []clientv3.Op
		if !keep {
			// A reservation that was the caller's already moves to the new lease; the one before
			// ends with its ttl.
			puts = append(puts, clientv3.OpPut(key, value, clientv3.WithLease(lease.ID)))
		}
		if mark != "" {
			puts = append(puts, clientv3.OpPut(mark, value, clientv3.WithLease(lease.ID)))
		}
		// A key that is not there compares with a revision of 0.
		resp, err := cli.Txn(ctx).If(clientv3.Compare(clientv3.ModRevision(key), "=", r.Revision)).Then(puts...).Commit()
		if err == nil && resp.Succeeded {
			return value, int64(lease.ID), nil
		}
		// An unused lease that is not revoked ends with its ttl.
		_, _ = cli.Revoke(ctx, lease.ID)
		if err != nil {
			return "", 0, err
		}
	}
}

// Reservation is a reservation Reserve took: its holder, "" when there is none, how long it lasts
// still, how long its lease was granted for, the lease, and the revision of its last change.
type Reservation struct {
	Holder       string
	TTL, Granted time.Duration
	Lease        int64
	Revision     int64
}

// Reservation reads the reservation at key with its lease; the zero Reservation when there is
// none.
func (cli *Client) Reservation(ctx context.Context, key string) (Reservation, error) {
	resp, err := cli.Get(ctx, key)
	if err != nil || len(resp.Kvs) == 0 {
		return Reservation{}, err
	}
	kv := resp.Kvs[0]
	r := Reservation{Holder: string(kv.Value), Lease: kv.Lease, Revision: kv.ModRevision}
	if kv.Lease == 0 {
		return r, nil
	}
	ttl, err := cli.TimeToLive(ctx, clientv3.LeaseID(kv.Lease))
	if err != nil {
		return Reservation{}, err
	}
	// A lease that expired since the read answers a TTL of -1.
	r.TTL, r.Granted = time.Duration(max(ttl.TTL, 0))*time.Second, time.Duration(ttl.GrantedTTL)*time.Second
	return r, nil
}

// Release deletes the reservation at key while value holds it and there is no key unless, as
// ReserveLease's mark, and reports whether it did. unless "" is no condition.
func (cli *Client) Release(ctx context.Context, key, value, unless string) (bool, error) {
	cmps := []clientv3.Cmp{clientv3.Compare(clientv3.Value(key), "=", value)}
	if unless != "" {
		cmps = append(cmps, clientv3.Compare(clientv3.CreateRevision(unless), "=", 0))
	}
	resp, err := cli.Txn(ctx).If(cmps...).Then(clientv3.OpDelete(key)).Commit()
	if err != nil {
		return false, err
	}
	return resp.Succeeded, nil
}

// ReleaseLease deletes the reservation at key while value holds it on lease, which ReserveLease
// granted, and the mark, unless "", while it is on lease, and reports whether it deleted the
// reservation. A reservation that moved to another lease since, as when the holder reserved again
// for longer, stays.
func (cli *Client) ReleaseLease(ctx context.Context, key, value string, lease int64, mark string) (bool, error) {
	ops := []clientv3.Op{clientv3.OpTxn(
		[]clientv3.Cmp{clientv3.Compare(clientv3.Value(key), "=", value), clientv3.Compare(clientv3.LeaseValue(key), "=", clientv3.LeaseID(lease))},
		[]clientv3.Op{clientv3.OpDelete(key)}, nil)}
	if mark != "" {
		ops = append(ops, clientv3.OpTxn(
			[]clientv3.Cmp{clientv3.Compare(clientv3.LeaseValue(mark), "=", clientv3.LeaseID(lease))},
			[]clientv3.Op{clientv3.OpDelete(mark)}, nil))
	}
	resp, err := cli.Txn(ctx).Then(ops...).Commit()
	if err != nil {
		return false, err
	}
	return resp.Responses[0].GetResponseTxn().Succeeded, nil
}

// Unreserve deletes the reservation at key while value holds it, on lease unless that is 0, and
// the mark, unless "", while value is there too. It returns whether it deleted the reservation,
// and the holder at key otherwise, "" when there is none.
func (cli *Client) Unreserve(ctx context.Context, key, value string, lease int64, mark string) (bool, string, error) {
	cmps := []clientv3.Cmp{clientv3.Compare(clientv3.Value(key), "=", value)}
	if lease != 0 {
		cmps = append(cmps, clientv3.Compare(clientv3.LeaseValue(key), "=", clientv3.LeaseID(lease)))
	}
	ops := []clientv3.Op{clientv3.OpDelete(key)}
	if mark != "" {
		ops = append(ops, clientv3.OpTxn([]clientv3.Cmp{clientv3.Compare(clientv3.Value(mark), "=", value)}, []clientv3.Op{clientv3.OpDelete(mark)}, nil))
	}
	resp, err := cli.Txn(ctx).If(cmps...).Then(ops...).Else(clientv3.OpGet(key)).Commit()
	if err != nil {
		return false, "", err
	}
	if resp.Succeeded {
		return true, value, nil
	}
	if kvs := resp.Responses[0].GetResponseRange().Kvs; len(kvs) > 0 {
		return false, string(kvs[0].Value), nil
	}
	return false, "", nil
}

// Reserved returns the value at key, "" when there is none.
func (cli *Client) Reserved(ctx context.Context, key string) (string, error) {
	resp, err := cli.Get(ctx, key)
	if err != nil || len(resp.Kvs) == 0 {
		return "", err
	}
	return string(resp.Kvs[0].Value), nil
}
