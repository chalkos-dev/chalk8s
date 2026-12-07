package hooks

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/chalkos-dev/chalkos/pkg/hook"
	"github.com/chalkos-dev/chalkos/pkg/strs"

	"github.com/chalkos-dev/chalkos-k8s/pkg/agent"
)

// The budgets of the rotations' hooks that take longer than one round of requests:
//   - restartTimeout: the restart of the add-ons, which waits for kube-root-ca.crt and their
//     rollouts, or the kubelet's restart;
//   - reencryptTimeout: the rewrite of every encrypted object.
const (
	restartTimeout   = 10 * time.Minute
	reencryptTimeout = 30 * time.Minute
)

// Restarted are restart-addons' facts.
type Restarted = agent.Restarted

// NotesArgs are rotation-notes' arguments: the material or group that rotates.
type NotesArgs struct {
	Target string `json:"target"`
}

// TokenSecrets are token-secrets' facts: the Secrets of type kubernetes.io/service-account-token,
// as namespace/name.
type TokenSecrets struct {
	Secrets []string `json:"secrets"`
}

// renewKubeletServing has the node's kubelet request a new serving certificate, issued by the
// kubelet serving CA that issues now, as a rotation of the cluster's CAs needs.
func (h *Hooks) renewKubeletServing(ctx context.Context, _ hook.Call, _ hook.None) hook.Result[hook.None] {
	if err := askWithin(ctx, restartTimeout, h.o.Socket, http.MethodPost, "/renew-kubelet-serving", nil, &struct{}{}); err != nil {
		return failed[hook.None](err)
	}
	return hook.OK(hook.None{}, "the kubelet requests a new serving certificate")
}

// restartAddons restarts the workloads of the cluster's add-ons, so their pods read the CAs and
// service-account tokens the control plane uses now.
func (h *Hooks) restartAddons(ctx context.Context, _ hook.Call, _ hook.None) hook.Result[Restarted] {
	var r Restarted
	if err := askWithin(ctx, restartTimeout, h.o.Socket, http.MethodPost, "/restart-addons", nil, &r); err != nil {
		return failed[Restarted](err)
	}
	msg := "restarted " + strs.Count(len(r.Restarted), "workload")
	if len(r.NotWaited) > 0 {
		msg += "; not waited for, as they update their pods only when deleted: " + strings.Join(r.NotWaited, ", ")
	}
	return hook.OK(r, "%s", msg)
}

// tokenSecrets lists the Secrets of service-account tokens, which hold tokens nothing signs again
// after a rotation of the service-account key.
func (h *Hooks) tokenSecrets(ctx context.Context, _ hook.Call, _ hook.None) hook.Result[TokenSecrets] {
	var names []string
	if err := askWithin(ctx, apiTimeout, h.o.Socket, http.MethodGet, "/token-secrets", nil, &names); err != nil {
		return failed[TokenSecrets](err)
	}
	return hook.OK(TokenSecrets{Secrets: names}, "%s", strs.Count(len(names), "token Secret"))
}

// reencryptSecrets rewrites the encrypted objects, which the API server writes with the key it
// encrypts with now.
func (h *Hooks) reencryptSecrets(ctx context.Context, _ hook.Call, _ hook.None) hook.Result[agent.Reencrypted] {
	var r agent.Reencrypted
	if err := askWithin(ctx, reencryptTimeout, h.o.Socket, http.MethodPost, "/reencrypt", nil, &r); err != nil {
		return failed[agent.Reencrypted](err)
	}
	if old := r.Encrypted.Old(); old > 0 {
		return hook.Retry[agent.Reencrypted](agentRetry, "rewrote %s; etcd still holds %s encrypted with another key than %s", strs.Count(r.Rewritten, "object"), strs.Count(old, "object"), r.Encrypted.Current)
	}
	return hook.OK(r, "rewrote %s, every one encrypted with %s", strs.Count(r.Rewritten, "object"), r.Encrypted.Current)
}

// encryptedCurrent checks that etcd holds no object encrypted with another key than the one the
// control plane encrypts with now, as before an encryption key's finish removes the old key.
func (h *Hooks) encryptedCurrent(ctx context.Context, _ hook.Call, _ hook.None) hook.Result[agent.Encrypted] {
	var e agent.Encrypted
	if err := askWithin(ctx, etcdStateTimeout, h.o.Socket, http.MethodGet, "/encrypted", nil, &e); err != nil {
		return failed[agent.Encrypted](err)
	}
	if old := e.Old(); old > 0 {
		return hook.Retry[agent.Encrypted](agentRetry, "etcd holds %s encrypted with another key than %s, which removing the old key would lose", strs.Count(old, "object"), e.Current)
	}
	return hook.OK(e, "every encrypted object uses %s", e.Current)
}

// rotationNotes are the lines a rotation's pause prints for the operator: after the cluster's CAs'
// accept, that kubeconfigs need issuing again after the finish; after the service-account key's
// refresh, the Secrets of service-account tokens of the old key.
func (h *Hooks) rotationNotes(ctx context.Context, _ hook.Call, a NotesArgs) hook.Result[hook.None] {
	switch a.Target {
	case "cas":
		return hook.OK(hook.None{}, "Kubeconfigs issued during the rotation trust the old Kubernetes CA besides the new one; issue them again after the finish, with chalkctl k8s kubeconfig.")
	case "serviceAccountKey":
		var names []string
		if err := askWithin(ctx, apiTimeout, h.o.Socket, http.MethodGet, "/token-secrets", nil, &names); err != nil {
			return failed[hook.None](err)
		}
		return hook.OK(hook.None{}, "%s", tokenSecretsNote(names))
	}
	return hook.OK(hook.None{}, "")
}

// tokenSecretsNote is the note of the Secrets of service-account tokens, which nothing signs again
// and which are refused after the finish; empty without any.
func tokenSecretsNote(secrets []string) string {
	if len(secrets) == 0 {
		return ""
	}
	return "These Secrets of type kubernetes.io/service-account-token hold tokens of the old key, which nothing signs again and which are refused after the finish; recreate them: " + strings.Join(secrets, ", ")
}
