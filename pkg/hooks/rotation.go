package hooks

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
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

// SwitchedArgs are tokens-current's arguments: when every node applied the rotation's switch.
type SwitchedArgs struct {
	Switched time.Time `json:"switched"`
}

// switchedQuery is the agent's query of the switch at t.
func switchedQuery(t time.Time) string {
	return "?switched=" + url.QueryEscape(t.UTC().Format(time.RFC3339Nano))
}

// listedAtMost is how many pods or Secrets a guard's answer names.
const listedAtMost = 10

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

// podsTrustCA checks that no running pod read its service account's CAs before a rotation of the
// Kubernetes CAs began: such a pod trusts the old Kubernetes CA alone, and loses the API server at
// the finish unless it is restarted.
func (h *Hooks) podsTrustCA(ctx context.Context, _ hook.Call, _ hook.None) hook.Result[agent.PodsTrustCA] {
	var p agent.PodsTrustCA
	if err := askWithin(ctx, apiTimeout, h.o.Socket, http.MethodGet, "/pods-trust-ca", nil, &p); err != nil {
		return failed[agent.PodsTrustCA](err)
	}
	if len(p.Pods) > 0 {
		return hook.Denied[agent.PodsTrustCA](ReasonNeedsRestart, "restart the pods that started before the rotation, which trust the old Kubernetes CA alone and lose the API server at the finish (%s): %s",
			strs.Count(len(p.Pods), "pod"), listed(p.Pods))
	}
	return hook.OK(p, "every running pod trusts the new Kubernetes CA")
}

// tokensCurrent checks that no pod holds a projected service-account token the old key signed,
// and that no Secret of type kubernetes.io/service-account-token holds one.
func (h *Hooks) tokensCurrent(ctx context.Context, _ hook.Call, a SwitchedArgs) hook.Result[agent.Tokens] {
	var t agent.Tokens
	if err := askWithin(ctx, apiTimeout, h.o.Socket, http.MethodGet, "/tokens"+switchedQuery(a.Switched), nil, &t); err != nil {
		return failed[agent.Tokens](err)
	}
	switch {
	case len(t.Secrets) > 0:
		return hook.Denied[agent.Tokens](ReasonRecreate, "delete and recreate the Secrets of type kubernetes.io/service-account-token that hold tokens of the old key, which nothing signs again (%s): %s",
			strs.Count(len(t.Secrets), "Secret"), listed(t.Secrets))
	case len(t.Pods) > 0:
		return hook.Retry[agent.Tokens](time.Until(t.RenewedBy), "%s may hold projected tokens of the old key until %s, when their kubelets renew them",
			strs.Count(len(t.Pods), "pod"), t.RenewedBy.UTC().Format(time.RFC3339))
	}
	return hook.OK(t, "every pod's token and every token Secret is of the new key")
}

// listed names the first listedAtMost of names, and how many more there are.
func listed(names []string) string {
	if len(names) <= listedAtMost {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:listedAtMost], ", ") + fmt.Sprintf(" and %d more", len(names)-listedAtMost)
}
