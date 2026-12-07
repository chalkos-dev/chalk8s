package hooks

import (
	"testing"

	hookv1 "github.com/chalkos-dev/chalkos/pkg/api/hook/v1"

	"github.com/chalkos-dev/chalkos-k8s/pkg/agent"
)

// etcd-members lists the members as rows; etcd-leave and etcd-remove-member pass their arguments
// to the agent; a refusal of the agent is DENIED with its reason, an agent that fails otherwise
// is asked again.
func TestEtcdHooks(t *testing.T) {
	var removed, left map[string]any
	socket := serveAgent(t, map[string]any{
		"GET /etcd/members": []agent.EtcdMember{
			{Name: "cp1", ID: "8f3a1c62d0e94b17", Leader: true},
			{Name: "cp2", ID: "2d01aa7c5b3e9f04", Learner: true, Unhealthy: "no answer"},
		},
		"POST /etcd/remove-member": func(body map[string]any) any {
			removed = body
			return agent.EtcdMember{Name: "cp2", ID: "2d01aa7c5b3e9f04"}
		},
		"POST /etcd/leave": func(body map[string]any) any {
			left = body
			return struct{}{}
		},
	})
	r := run(t, socket, "etcd-members")
	members, _ := r.GetFacts().AsMap()["members"].([]any)
	if !ok(r) || len(members) != 2 || r.GetMessage() != "members: 2" {
		t.Fatalf("etcd-members: %v", r)
	}
	cp1, cp2 := members[0].(map[string]any), members[1].(map[string]any)
	if cp1["voter"] != true || cp1["leader"] != true || cp1["healthy"] != true || cp2["voter"] != false || cp2["healthy"] != false || cp2["problem"] != "no answer" {
		t.Errorf("etcd-members rows: %v", members)
	}
	r = runWith(t, socket, "etcd-remove-member", map[string]any{"member": "cp2", "ignoreQuorum": true, "leader": "cp1"})
	if !ok(r) || r.GetMessage() != "removed the etcd member cp2 (2d01aa7c5b3e9f04)" ||
		removed["member"] != "cp2" || removed["ignoreQuorum"] != true || removed["leader"] != "cp1" {
		t.Errorf("etcd-remove-member: %v, asked %v", r, removed)
	}
	r = runWith(t, socket, "etcd-leave", map[string]any{"throughOthers": true, "leader": "cp2"})
	if !ok(r) || r.GetMessage() != "cp1 left etcd; reinstall it to join the cluster again" || left["throughOthers"] != true || left["leader"] != "cp2" {
		t.Errorf("etcd-leave: %v, asked %v", r, left)
	}

	refusing := serveAgent(t, map[string]any{
		"POST /etcd/leave": &agent.Refusal{Reason: agent.ReasonQuorum, Message: "the voters left keep no quorum"},
	})
	if r := runWith(t, refusing, "etcd-leave", map[string]any{"throughOthers": false, "leader": ""}); !denied(r, agent.ReasonQuorum) || r.GetMessage() != "the voters left keep no quorum" {
		t.Errorf("etcd-leave the agent refuses: %v", r)
	}
	if r := run(t, refusing, "etcd-members"); r.GetResult() != hookv1.RunResponse_RESULT_RETRY {
		t.Errorf("etcd-members the agent fails: %v", r)
	}
}
