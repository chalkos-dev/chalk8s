package hooks

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/chalkos-dev/chalkos-k8s/pkg/agent"
	"github.com/chalkos-dev/chalkos/pkg/hook"
)

// The budgets of the etcd hooks, each the hook's timeout, which its request to the agent ends
// before (askWithin):
//   - etcdMembersTimeout: the agent's members, health and leader, under one request to etcd, or
//     its read or deletion of etcd's restart reservation;
//   - removeTimeout: the agent's two requests to etcd, the members and the removal;
//   - leaveTimeout: a leave, the removal of the node's member and the stop of its control plane
//     and etcd.
const (
	etcdMembersTimeout = agent.DefaultEtcdTimeout + 15*time.Second
	removeTimeout      = 2*agent.DefaultEtcdTimeout + 15*time.Second
	leaveTimeout       = 5 * time.Minute
)

// EtcdMembers are the facts of etcd-members: the members of the node's etcd cluster.
type EtcdMembers struct {
	Members []EtcdMemberRow `json:"members"`
}

// EtcdMemberRow is a member as etcd-members lists it.
type EtcdMemberRow struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	Voter   bool   `json:"voter"`
	Leader  bool   `json:"leader"`
	Healthy bool   `json:"healthy"`
	Problem string `json:"problem"`
}

// LeaveArgs are the arguments of etcd-leave: whether to remove the node's member through the
// other members although it does not answer itself, and the member to hand the leadership to.
type LeaveArgs struct {
	ThroughOthers bool   `json:"throughOthers"`
	Leader        string `json:"leader"`
}

// RemoveMemberArgs are the arguments of etcd-remove-member: the member by name or ID, whether to
// remove it although the voters left would not keep a healthy quorum, and the member to hand the
// leadership to.
type RemoveMemberArgs struct {
	Member       string `json:"member"`
	IgnoreQuorum bool   `json:"ignoreQuorum"`
	Leader       string `json:"leader"`
}

// etcdMembers lists the members of the node's etcd cluster, as its own member sees them.
func (h *Hooks) etcdMembers(ctx context.Context, _ hook.Call, _ hook.None) hook.Result[EtcdMembers] {
	var list []agent.EtcdMember
	if err := askWithin(ctx, etcdMembersTimeout, h.o.Socket, http.MethodGet, "/etcd/members", nil, &list); err != nil {
		return failed[EtcdMembers](err)
	}
	rows := EtcdMembers{Members: []EtcdMemberRow{}}
	for _, m := range list {
		rows.Members = append(rows.Members, EtcdMemberRow{Name: m.Name, ID: m.ID, Voter: !m.Learner, Leader: m.Leader, Healthy: m.Unhealthy == "", Problem: m.Unhealthy})
	}
	return hook.OK(rows, "members: %d", len(rows.Members))
}

// etcdLeave takes the node out of etcd.
func (h *Hooks) etcdLeave(ctx context.Context, c hook.Call, a LeaveArgs) hook.Result[hook.None] {
	req := agent.LeaveRequest{ThroughOthers: a.ThroughOthers, Leader: a.Leader}
	if err := askWithin(ctx, leaveTimeout, h.o.Socket, http.MethodPost, "/etcd/leave", req, &struct{}{}); err != nil {
		return failed[hook.None](err)
	}
	return hook.OK(hook.None{}, "%s left etcd; reinstall it to join the cluster again", c.Self)
}

// etcdRemoveMember removes another member from the node's etcd cluster.
func (h *Hooks) etcdRemoveMember(ctx context.Context, _ hook.Call, a RemoveMemberArgs) hook.Result[hook.None] {
	req := agent.RemoveMemberRequest{Member: a.Member, IgnoreQuorum: a.IgnoreQuorum, Leader: a.Leader}
	var m agent.EtcdMember
	if err := askWithin(ctx, removeTimeout, h.o.Socket, http.MethodPost, "/etcd/remove-member", req, &m); err != nil {
		return failed[hook.None](err)
	}
	return hook.OK(hook.None{}, "removed the etcd member %s (%s)", m.Name, m.ID)
}

// etcdRestartLock shows etcd's restart reservation: who holds it, since when and for how long
// at most.
func (h *Hooks) etcdRestartLock(ctx context.Context, _ hook.Call, _ hook.None) hook.Result[agent.RestartLock] {
	var l agent.RestartLock
	if err := askWithin(ctx, etcdMembersTimeout, h.o.Socket, http.MethodGet, "/etcd/restart", nil, &l); err != nil {
		return failed[agent.RestartLock](err)
	}
	if l.Holder == "" {
		return hook.OK(l, "no one holds etcd's restart reservation")
	}
	return hook.OK(l, "%s holds etcd's restart reservation since %s, for %s more at most (lease %s of %s)", l.Holder, l.Since.Format(time.RFC3339), l.TTL, l.LeaseID, l.Lease)
}

// etcdRestartUnlock deletes etcd's restart reservation while the holder it names holds it, as
// after its holder was lost.
func (h *Hooks) etcdRestartUnlock(ctx context.Context, _ hook.Call, a agent.RestartUnlockArgs) hook.Result[agent.RestartUnlocked] {
	var u agent.RestartUnlocked
	if err := askWithin(ctx, etcdMembersTimeout, h.o.Socket, http.MethodPost, "/etcd/restart/unlock", a, &u); err != nil {
		return failed[agent.RestartUnlocked](err)
	}
	if !u.Deleted {
		return hook.OK(u, "no one holds etcd's restart reservation")
	}
	return hook.OK(u, "deleted etcd's restart reservation of %s", u.Holder)
}

// failed answers an error of the agent: DENIED with its reason when it refused, RETRY otherwise,
// as when it or etcd does not answer.
func failed[F any](err error) hook.Result[F] {
	if r, ok := errors.AsType[*agent.Refusal](err); ok {
		return hook.Denied[F](r.Reason, "%s", r.Message)
	}
	return hook.Retry[F](agentRetry, "%v", err)
}

// agentMargin is what a hook keeps of its budget after its request to the agent ends, to answer
// a problem or RETRY before chalkd's deadline.
const agentMargin = 5 * time.Second

// askWithin asks the agent as agent.Ask does, with a deadline agentMargin before the end of the
// hook's budget.
func askWithin(ctx context.Context, budget time.Duration, socket, method, endpoint string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, budget-agentMargin)
	defer cancel()
	return agent.Ask(ctx, socket, method, endpoint, in, out)
}
