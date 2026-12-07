package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	knode "github.com/chalkos-dev/chalk8s/pkg/kubernetes/node"
)

// Socket is where the agent answers the flavor's hooks, which ask it what only it knows.
const Socket = "/run/chalk8s/agent.sock"

// Busy says why a delivery should wait, or "" when none needs to: while the join adds the node's
// etcd member and promotes it, a delivery that restarts the agent would leave a learner behind.
// A join that waits for the cluster keeps no delivery waiting: one may be what it waits for.
func (a *Agent) Busy() string {
	k := a.k
	if m, _, err := k.state.ReadMembership(); err != nil || m != knode.MembershipJoining {
		return ""
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.joining && !k.joinWaiting {
		return "the node is joining the cluster's etcd: " + k.joinStep
	}
	return ""
}

// busyAnswer is what GET /busy answers.
type busyAnswer struct {
	Busy string `json:"busy"`
}

// HealthAnswer is what GET /health answers: whether the agent decided the node's health, and why
// a node it decided is not healthy, empty when it is.
type HealthAnswer struct {
	Decided bool   `json:"decided"`
	Problem string `json:"problem,omitempty"`
}

// BootstrapAnswer is what POST /bootstrap answers: how many objects the control plane applied,
// whether the node was bootstrapped already, and the ID of the etcd cluster it is a member of.
type BootstrapAnswer struct {
	Applied   int    `json:"applied"`
	Already   bool   `json:"already"`
	ClusterID string `json:"clusterId"`
}

// errorAnswer is what an endpoint answers that failed.
type errorAnswer struct {
	Error string `json:"error"`
}

// bootstrap bootstraps the node, or tells it is a member already, and gives its cluster's ID.
func (a *Agent) bootstrap(ctx context.Context) (BootstrapAnswer, error) {
	applied, err := a.Bootstrap(ctx)
	var b BootstrapAnswer
	switch {
	case errors.Is(err, ErrBootstrappedAlready):
		b.Already = true
	case err != nil:
		return BootstrapAnswer{}, err
	}
	b.Applied = applied
	e, err := a.k.etcdFact(ctx)
	if err != nil {
		return BootstrapAnswer{}, fmt.Errorf("the bootstrapped node's etcd: %w", err)
	}
	b.ClusterID = e.ClusterID
	return b, nil
}

// Serve answers the hooks on the Unix socket path until ctx ends: GET /busy, why a delivery should
// wait; GET /facts, the node's facts; GET /health, the node's health; POST /bootstrap, the
// bootstrap of the node. The socket is readable by root alone, as the hooks run.
func (a *Agent) Serve(ctx context.Context, path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /busy", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, busyAnswer{Busy: a.Busy()}, nil)
	})
	mux.HandleFunc("GET /facts", func(w http.ResponseWriter, r *http.Request) {
		f, err := a.Facts(r.Context())
		answer(w, f, err)
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		decided, err := a.Health(r.Context())
		h := HealthAnswer{Decided: decided}
		if err != nil {
			h.Problem = err.Error()
		}
		answer(w, h, nil)
	})
	mux.HandleFunc("POST /bootstrap", func(w http.ResponseWriter, r *http.Request) {
		b, err := a.bootstrap(r.Context())
		answer(w, b, err)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// answer writes v as JSON, or err with status 500.
func answer(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		v = errorAnswer{Error: err.Error()}
	}
	_ = json.NewEncoder(w).Encode(v)
}

// Ask calls the agent at the socket path with the method on the endpoint, such as GET /facts,
// and decodes its answer into out. An endpoint that failed is an error with the agent's words.
func Ask(ctx context.Context, path, method, endpoint string, out any) error {
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		},
	}}
	req, err := http.NewRequestWithContext(ctx, method, "http://agent"+endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e errorAnswer
		if err := json.NewDecoder(resp.Body).Decode(&e); err != nil || e.Error == "" {
			return fmt.Errorf("the agent answers %s", resp.Status)
		}
		return errors.New(e.Error)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// AskBusy asks the agent at the socket path why a delivery should wait; "" when nothing keeps it
// waiting.
func AskBusy(ctx context.Context, path string) (string, error) {
	var b busyAnswer
	err := Ask(ctx, path, http.MethodGet, "/busy", &b)
	return b.Busy, err
}
