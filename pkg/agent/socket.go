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

// Serve answers the hooks on the Unix socket path until ctx ends: GET /busy, why a delivery should
// wait. The socket is readable by root alone, as the hooks run.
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
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(busyAnswer{Busy: a.Busy()})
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

// AskBusy asks the agent at the socket path why a delivery should wait; "" when nothing keeps it
// waiting.
func AskBusy(ctx context.Context, path string) (string, error) {
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		},
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://agent/busy", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the agent answers %s", resp.Status)
	}
	var b busyAnswer
	if err := json.NewDecoder(resp.Body).Decode(&b); err != nil {
		return "", err
	}
	return b.Busy, nil
}
