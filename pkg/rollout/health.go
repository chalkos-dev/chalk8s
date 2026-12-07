package rollout

import (
	"fmt"
	"strings"

	"github.com/chalkos-dev/chalkos/pkg/strs"
)

// EtcdHealth are etcd-health's facts, which cluster health's expect reads as facts.etcd.
type EtcdHealth struct {
	Etcd EtcdHealthFacts `json:"etcd"`
}

// EtcdHealthFacts are etcd's voters and learners with their health, the voter that leads ("" while
// none does) and the cluster's ID as 16 hex digits.
type EtcdHealthFacts struct {
	Voters    []MemberHealth `json:"voters"`
	Learners  []MemberHealth `json:"learners"`
	Leader    string         `json:"leader"`
	ClusterID string         `json:"clusterId"`
}

// MemberHealth is an etcd member's name and health; why it is unhealthy, "" when healthy.
type MemberHealth struct {
	Name      string `json:"name"`
	Healthy   bool   `json:"healthy"`
	Unhealthy string `json:"unhealthy,omitempty"`
}

// NewEtcdHealth are the facts of the members, by health.
func NewEtcdHealth(members []Member, clusterID string) EtcdHealth {
	h := EtcdHealth{Etcd: EtcdHealthFacts{Voters: []MemberHealth{}, Learners: []MemberHealth{}, ClusterID: clusterID}}
	for _, m := range members {
		mh := MemberHealth{Name: memberName(m), Healthy: m.Unhealthy == "", Unhealthy: m.Unhealthy}
		if m.Learner {
			h.Etcd.Learners = append(h.Etcd.Learners, mh)
			continue
		}
		h.Etcd.Voters = append(h.Etcd.Voters, mh)
		if m.Leader {
			h.Etcd.Leader = mh.Name
		}
	}
	return h
}

// APIServers are api-servers' facts: the API server of each control plane, as its mirror pod
// shows it, and each Node's readiness.
type APIServers struct {
	APIServers []APIServer `json:"apiServers"`
	Nodes      []NodeReady `json:"nodes"`
}

// APIServer is a control plane's API server: whether its pod is Ready and the release its image
// names.
type APIServer struct {
	Node    string `json:"node"`
	Ready   bool   `json:"ready"`
	Version string `json:"version"`
}

// NodeReady is whether a Node's Ready condition is True.
type NodeReady struct {
	Name  string `json:"name"`
	Ready bool   `json:"ready"`
}

// DrainArgs are drain's: the Node, whether pods with emptyDir volumes are evicted too, and how
// long to wait for the pods, as a Go duration; empty waits five minutes.
type DrainArgs struct {
	Node           string `json:"node"`
	DeleteEmptyDir bool   `json:"deleteEmptyDir,omitempty"`
	Timeout        string `json:"timeout,omitempty"`
}

// Drained are drain's facts: whether the Node is marked as an upgrade's cordon, and its pods, as
// namespace/name, evicted, kept and without a controller.
type Drained struct {
	Marked    bool     `json:"marked"`
	Evicted   []string `json:"evicted"`
	Kept      []string `json:"kept"`
	Unmanaged []string `json:"unmanaged"`
}

// DrainMessage is drain's message of a drain that went through: the cordon, the pods evicted and
// kept, and the pods without a controller, which nothing starts elsewhere.
func DrainMessage(d Drained) string {
	cordon := "cordoned"
	if !d.Marked {
		cordon = "was cordoned before and stays so"
	}
	msg := fmt.Sprintf("%s, evicted %s, kept %d", cordon, strs.Count(len(d.Evicted), "pod"), len(d.Kept)+len(d.Unmanaged))
	if len(d.Unmanaged) > 0 {
		msg += fmt.Sprintf("; keeps pods without a controller: %s; nothing starts them elsewhere, and they are deleted for good if the node stays down longer than their tolerations allow", strings.Join(d.Unmanaged, ", "))
	}
	return msg
}

// NodeArgs name a Node.
type NodeArgs struct {
	Node string `json:"node"`
}

// Uncordoned are uncordon's facts: whether the Node was an upgrade's cordon and is schedulable
// again.
type Uncordoned struct {
	Uncordoned bool `json:"uncordoned"`
}

// MoveLeaderArgs are etcd-move-leader's: the member etcd's leadership moves away from, and the
// member to hand it to; empty is the first healthy voter.
type MoveLeaderArgs struct {
	Away   string `json:"away"`
	Leader string `json:"leader"`
}

// VIPReleased are vip-release's facts: whether the node held the VIPs, which another control plane
// holds now unless none is healthy.
type VIPReleased struct {
	Released bool `json:"released"`
}

// Moved are etcd-move-leader's facts: the member that leads after it, which is the one that led
// when it led no more than Away.
type Moved struct {
	Leader string `json:"leader"`
}
