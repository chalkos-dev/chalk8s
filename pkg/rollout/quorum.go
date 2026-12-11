// Package rollout holds the k8s flavor's decisions of a rollout, which its hooks answer: whether
// etcd keeps its quorum, how a change of the cluster is split into stages and whether a node's
// components run what it was given. They are functions of what the hooks read, so unit tests and
// simulations run the same decisions.
package rollout

import (
	"fmt"
	"strings"
	"time"

	"github.com/chalkos-dev/chalkos/pkg/hook"
	"github.com/chalkos-dev/chalkos/pkg/strs"
)

// The reasons the rollout's hooks deny with.
const (
	EmptyDirVolumes      = "EMPTYDIR_VOLUMES"
	DrainFailed          = "DRAIN_FAILED"
	DowngradeUnsupported = "DOWNGRADE_UNSUPPORTED"
	MinorSkipped         = "MINOR_SKIPPED"
	MajorDiffers         = "MAJOR_DIFFERS"
	KubeletNewer         = "KUBELET_NEWER"
	KubeletTooOld        = "KUBELET_TOO_OLD"
	VersionsDiffer       = "VERSIONS_DIFFER"
	VersionUnknown       = "VERSION_UNKNOWN"
)

// PlanReasons are the reasons the plan hook denies with.
var PlanReasons = []string{VersionsDiffer, MajorDiffers, MinorSkipped, DowngradeUnsupported, KubeletNewer, KubeletTooOld, VersionUnknown}

// QuorumArgs are etcd-quorum's: the node that reboots (Reboot) or whose API server restarts.
type QuorumArgs struct {
	Node   string `json:"node"`
	Reboot bool   `json:"reboot"`
}

// Member is a member of etcd as the etcd hooks give it: its ID in hex, its name (empty while it
// has not started), why it is unhealthy ("" when healthy) and whether it leads.
type Member struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	PeerURLs  []string `json:"peerUrls"`
	Learner   bool     `json:"learner"`
	Unhealthy string   `json:"unhealthy,omitempty"`
	Leader    bool     `json:"leader"`
}

// The waits of etcd-quorum's RETRY answers: for a learner to be promoted, and for unhealthy
// members to come back.
const (
	learnerRetry   = 10 * time.Second
	unhealthyRetry = 5 * time.Second
)

// Quorum says whether etcd keeps its quorum while a.Node reboots or restarts its API server:
// OK when its other voters are healthy and enough, or when it is no member; RETRY while a member
// is a learner or too few others are healthy. A reboot keeps every voter, so the quorum counts
// them all, the rebooting one included: with 4 voters a reboot needs 3 healthy others. Fewer than
// three voters, which lose the quorum while one is down, is no denial here: the descriptor's
// disruptive condition asks --allow-disruption for it. A reservationError, why etcd's restart
// reservation could not be read, is RETRY too: a member that restarts for a renewal of its
// certificates may count as healthy then.
func Quorum(members []Member, reservationError string, a QuorumArgs) hook.Result[hook.None] {
	if reservationError != "" {
		return hook.Retry[hook.None](unhealthyRetry, "cannot read etcd's restart reservation: %s", reservationError)
	}
	retry, message := KeepsQuorum(members, a)
	if retry > 0 {
		return hook.Retry[hook.None](retry, "%s", message)
	}
	return hook.OK(hook.None{}, "%s", message)
}

// KeepsQuorum is Quorum's decision: the time to wait before asking again, zero when etcd keeps
// its quorum, and why.
func KeepsQuorum(members []Member, a QuorumArgs) (retry time.Duration, message string) {
	voters, healthy, own := 0, 0, false
	var down []string
	for _, m := range members {
		switch {
		case m.Learner:
			return learnerRetry, fmt.Sprintf("etcd member %s is a learner yet; it joins first", memberName(m))
		case m.Name == a.Node:
			own = true
		case m.Unhealthy == "":
			healthy++
		default:
			down = append(down, fmt.Sprintf("; %s: %s", memberName(m), m.Unhealthy))
		}
		voters++
	}
	quorum := voters/2 + 1
	switch {
	case !own:
		// A control plane that is no etcd member takes nothing of etcd down.
		return 0, fmt.Sprintf("%s is no etcd member", a.Node)
	case voters-1 < quorum:
		if !a.Reboot {
			return 0, fmt.Sprintf("etcd has %s; the API server of %s restarts", strs.Count(voters, "voter"), a.Node)
		}
		return 0, fmt.Sprintf("etcd has %s, and without %s fewer than the %d its quorum needs", strs.Count(voters, "voter"), a.Node, quorum)
	case healthy < quorum:
		return unhealthyRetry, fmt.Sprintf("without %s etcd has %s of %d, fewer than the %d its quorum needs%s", a.Node, strs.Count(healthy, "healthy voter"), voters, quorum, strings.Join(down, ""))
	}
	return 0, fmt.Sprintf("without %s etcd has %s of %d", a.Node, strs.Count(healthy, "healthy voter"), voters)
}

// memberName is a member's name, or its ID while it has not started.
func memberName(m Member) string {
	if m.Name == "" {
		return fmt.Sprintf("%s (not started)", m.ID)
	}
	return m.Name
}
