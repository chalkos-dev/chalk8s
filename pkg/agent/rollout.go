package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/etcd"
	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/manifests"
	"github.com/chalkos-dev/chalkos-k8s/pkg/rollout"
)

// EtcdState is what the rollout's etcd hooks read: etcd's members with their health and the one
// that leads, and the cluster's ID as 16 hex digits.
type EtcdState struct {
	Members   []rollout.Member `json:"members"`
	ClusterID string           `json:"clusterId"`
	// ReservationError says why etcd's restart reservation could not be read, so a member that
	// restarts for a renewal of its certificates or a reboot may count as healthy.
	ReservationError string `json:"reservationError,omitempty"`
}

// etcdState reads etcd's members, their health and the leader through the node's own member.
func (k *side) etcdState(ctx context.Context) (*etcd.Client, []etcd.Member, map[uint64]error, etcd.Member, error) {
	cp, err := k.etcdMember()
	if err != nil {
		return nil, nil, nil, etcd.Member{}, err
	}
	cli, err := k.dialEtcd(cp.cluster, cp.share)
	if err != nil {
		return nil, nil, nil, etcd.Member{}, err
	}
	members, err := cli.Members(ctx)
	if err != nil {
		cli.Close()
		return nil, nil, nil, etcd.Member{}, err
	}
	unhealthy := cli.Health(ctx, members)
	leader, _ := cli.Leader(ctx, members, unhealthy)
	return cli, members, unhealthy, leader, nil
}

// EtcdState is etcd's members with their health and the leader, as the node's own member sees
// them. The node must be an etcd member; an error that is no *Refusal means its member did not
// answer.
func (a *Agent) EtcdState(ctx context.Context) (EtcdState, error) {
	k := a.k
	ctx, cancel := k.etcdRequest(ctx)
	defer cancel()
	cli, members, unhealthy, leader, err := k.etcdState(ctx)
	if err != nil {
		return EtcdState{}, err
	}
	defer cli.Close()
	restarting, err := cli.Reserved(ctx, etcdRestartKey)
	st := EtcdState{Members: rolloutMembers(members, unhealthy, leader, restarting)}
	if err != nil {
		st.ReservationError = err.Error()
	}
	if e, err := k.etcdFact(ctx); err == nil {
		st.ClusterID = e.ClusterID
	}
	return st, nil
}

// rolloutMembers are the members as the rollout's etcd hooks give them. The member of the control
// plane restarting, which reserved etcd's restart for a renewal of its certificates or a reboot,
// counts as unhealthy, as it goes down any moment.
func rolloutMembers(members []etcd.Member, unhealthy map[uint64]error, leader etcd.Member, restarting string) []rollout.Member {
	list := []rollout.Member{}
	for _, m := range members {
		rm := rollout.Member{ID: fmt.Sprintf("%x", m.ID), Name: m.Name, PeerURLs: m.PeerURLs, Learner: m.Learner, Leader: leader.ID != 0 && m.ID == leader.ID}
		if rm.PeerURLs == nil {
			rm.PeerURLs = []string{}
		}
		switch err := unhealthy[m.ID]; {
		case err != nil:
			rm.Unhealthy = err.Error()
		case m.Name != "" && m.Name == restarting:
			rm.Unhealthy = "it holds etcd's restart reservation"
		}
		list = append(list, rm)
	}
	return list
}

// MoveLeader moves etcd's leadership away from the member away to the member leader, or the first
// healthy voter when leader is empty, and returns the member that leads after. A leadership that
// is not away's stays where it is.
func (a *Agent) MoveLeader(ctx context.Context, away, leader string) (string, error) {
	k := a.k
	ctx, cancel := k.etcdRequest(ctx)
	defer cancel()
	cli, members, unhealthy, current, err := k.etcdState(ctx)
	if err != nil {
		return "", err
	}
	defer cli.Close()
	if current.ID == 0 {
		return "", fmt.Errorf("etcd has no leader")
	}
	if current.Name != away {
		return current.Name, nil
	}
	to, err := cli.HandOff(ctx, members, unhealthy, current.ID, leader)
	if err != nil {
		return "", err
	}
	return to.Name, nil
}

// APIServers are each control plane's API server, as its mirror pod shows it, and each Node's
// readiness, through the node's own API server. The node must be an etcd member; an error that is
// no *Refusal means its API server did not answer.
func (a *Agent) APIServers(ctx context.Context) (rollout.APIServers, error) {
	cs, _, err := a.k.apiClient(a.k.etcdMember)
	if err != nil {
		return rollout.APIServers{}, err
	}
	pods, err := cs.CoreV1().Pods(metav1.NamespaceSystem).List(ctx, metav1.ListOptions{LabelSelector: manifests.Selector("kube-apiserver"), ResourceVersion: "0"})
	if err != nil {
		return rollout.APIServers{}, err
	}
	nodes, err := cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{ResourceVersion: "0"})
	if err != nil {
		return rollout.APIServers{}, err
	}
	f := rollout.APIServers{APIServers: []rollout.APIServer{}, Nodes: []rollout.NodeReady{}}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if _, mirror := pod.Annotations[corev1.MirrorPodAnnotationKey]; !mirror {
			continue
		}
		s := rollout.APIServer{Node: pod.Spec.NodeName, Ready: podReady(pod)}
		if len(pod.Spec.Containers) > 0 {
			s.Version = release(pod.Spec.Containers[0].Image)
		}
		f.APIServers = append(f.APIServers, s)
	}
	slices.SortFunc(f.APIServers, func(a, b rollout.APIServer) int { return strings.Compare(a.Node, b.Node) })
	for _, n := range nodes.Items {
		r := rollout.NodeReady{Name: n.Name}
		for _, c := range n.Status.Conditions {
			r.Ready = r.Ready || c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue
		}
		f.Nodes = append(f.Nodes, r)
	}
	slices.SortFunc(f.Nodes, func(a, b rollout.NodeReady) int { return strings.Compare(a.Name, b.Name) })
	return f, nil
}

// MaxDrainTimeout bounds how long a drain waits for pods.
const MaxDrainTimeout = 2 * defaultDrainTimeout

// Drain cordons the Node, marking it as an upgrade's, and evicts its pods through the node's own
// API server; the node must be an etcd member.
func (a *Agent) Drain(ctx context.Context, args rollout.DrainArgs) (rollout.Drained, error) {
	var timeout time.Duration
	if args.Timeout != "" {
		var err error
		if timeout, err = time.ParseDuration(args.Timeout); err != nil || timeout <= 0 || timeout > MaxDrainTimeout {
			return rollout.Drained{}, refuse(ReasonRefused, "timeout %q is no positive duration of at most %s", args.Timeout, MaxDrainTimeout)
		}
	}
	d, err := a.k.drain(ctx, drainArgs{Node: args.Node, Timeout: timeout, DeleteEmptyDir: args.DeleteEmptyDir})
	if err != nil {
		return rollout.Drained{}, err
	}
	return rollout.Drained{Marked: d.marked, Evicted: orEmpty(d.evicted), Kept: orEmpty(d.kept), Unmanaged: orEmpty(d.unmanaged)}, nil
}

// Uncordon makes the Node schedulable again when an upgrade cordoned it, and reports whether it
// did.
func (a *Agent) Uncordon(ctx context.Context, node string) (bool, error) {
	return a.k.uncordon(ctx, node)
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
