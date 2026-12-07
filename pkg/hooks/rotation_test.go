package hooks

import (
	"testing"

	hookv1 "github.com/chalkos-dev/chalkos/pkg/api/hook/v1"

	"github.com/chalkos-dev/chalkos-k8s/pkg/agent"
)

// The rotations' hooks answer from the agent: the kubelet's serving certificate, the add-ons'
// restart, the Secrets of service-account tokens, the rewrite and count of the encrypted
// objects, and the notes of a rotation's pause.
func TestRotationHooks(t *testing.T) {
	socket := serveAgent(t, map[string]any{
		"POST /renew-kubelet-serving": struct{}{},
		"POST /restart-addons":        agent.Restarted{Restarted: []string{"kube-system/Deployment/coredns", "kube-flannel/DaemonSet/kube-flannel-ds"}, NotWaited: []string{"default/StatefulSet/db"}},
		"GET /token-secrets":          []string{"default/old-token"},
		"POST /reencrypt":             agent.Reencrypted{Rewritten: 3, Encrypted: agent.Encrypted{ByKey: map[string]uint64{"chalkos-2": 3}, Current: "chalkos-2"}},
		"GET /encrypted":              agent.Encrypted{ByKey: map[string]uint64{"chalkos-1": 2, "chalkos-2": 210}, Current: "chalkos-2"},
	})
	for hook, want := range map[string]string{
		"renew-kubelet-serving": "the kubelet requests a new serving certificate",
		"restart-addons":        "restarted 2 workloads; not waited for, as they update their pods only when deleted: default/StatefulSet/db",
		"token-secrets":         "1 token Secret",
		"reencrypt-secrets":     "rewrote 3 objects, every one encrypted with chalkos-2",
	} {
		if r := run(t, socket, hook); !ok(r) || r.GetMessage() != want {
			t.Errorf("%s: %v, want OK %q", hook, r, want)
		}
	}
	if r := run(t, socket, "encrypted-current"); r.GetResult() != hookv1.RunResponse_RESULT_RETRY || r.GetMessage() != "etcd holds 2 objects encrypted with another key than chalkos-2, which removing the old key would lose" {
		t.Errorf("encrypted-current with objects of the old key: %v", r)
	}
	if r := runWith(t, socket, "rotation-notes", map[string]any{"target": "serviceAccountKey"}); !ok(r) || r.GetMessage() != tokenSecretsNote([]string{"default/old-token"}) {
		t.Errorf("rotation-notes of the service-account key: %v", r)
	}
	if r := runWith(t, socket, "rotation-notes", map[string]any{"target": "cas"}); !ok(r) || r.GetMessage() == "" {
		t.Errorf("rotation-notes of the CAs: %v", r)
	}

	current := serveAgent(t, map[string]any{
		"GET /encrypted":  agent.Encrypted{ByKey: map[string]uint64{"chalkos-2": 212}, Current: "chalkos-2"},
		"POST /reencrypt": agent.Reencrypted{Rewritten: 212, Encrypted: agent.Encrypted{ByKey: map[string]uint64{"chalkos-1": 1, "chalkos-2": 211}, Current: "chalkos-2"}},
	})
	if r := run(t, current, "encrypted-current"); !ok(r) || r.GetMessage() != "every encrypted object uses chalkos-2" {
		t.Errorf("encrypted-current: %v", r)
	}
	if r := run(t, current, "reencrypt-secrets"); r.GetResult() != hookv1.RunResponse_RESULT_RETRY {
		t.Errorf("reencrypt-secrets that left an object under the old key: %v", r)
	}
}
