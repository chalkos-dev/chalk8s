package hooks

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/chalkos-dev/chalkos-k8s/pkg/agent"
	"github.com/chalkos-dev/chalkos/pkg/hook"
)

// leaveTimeout bounds a leave of etcd: the removal of the node's member, the stop of its control
// plane and etcd.
const leaveTimeout = 5 * time.Minute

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
	if err := agent.Ask(ctx, h.o.Socket, http.MethodGet, "/etcd/members", nil, &list); err != nil {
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
	if err := agent.Ask(ctx, h.o.Socket, http.MethodPost, "/etcd/leave", req, &struct{}{}); err != nil {
		return failed[hook.None](err)
	}
	return hook.OK(hook.None{}, "%s left etcd; reinstall it to join the cluster again", c.Self)
}

// etcdRemoveMember removes another member from the node's etcd cluster.
func (h *Hooks) etcdRemoveMember(ctx context.Context, _ hook.Call, a RemoveMemberArgs) hook.Result[hook.None] {
	req := agent.RemoveMemberRequest{Member: a.Member, IgnoreQuorum: a.IgnoreQuorum, Leader: a.Leader}
	var m agent.EtcdMember
	if err := agent.Ask(ctx, h.o.Socket, http.MethodPost, "/etcd/remove-member", req, &m); err != nil {
		return failed[hook.None](err)
	}
	return hook.OK(hook.None{}, "removed the etcd member %s (%s)", m.Name, m.ID)
}

// failed answers an error of the agent: DENIED with its reason when it refused, RETRY otherwise,
// as when it or etcd does not answer.
func failed[F any](err error) hook.Result[F] {
	if r, ok := errors.AsType[*agent.Refusal](err); ok {
		return hook.Denied[F](r.Reason, "%s", r.Message)
	}
	return hook.Retry[F](agentRetry, "%v", err)
}
