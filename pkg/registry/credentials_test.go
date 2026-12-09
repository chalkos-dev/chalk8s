package registry_test

import (
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chalkos-dev/chalkos/pkg/nodetrust"
	"github.com/chalkos-dev/chalkos/pkg/pki"
	"github.com/chalkos-dev/chalkos/pkg/trustlists"

	"github.com/chalkos-dev/chalkos-k8s/pkg/registry"
	"github.com/chalkos-dev/chalkos-k8s/pkg/registry/registrytest"
)

// TestWritesVerifiedPerRequest refuses a write of an admin whose cluster CA the node's trust no
// longer holds, on the connection whose handshake the admin made before, and closes that
// connection.
func TestWritesVerifiedPerRequest(t *testing.T) {
	r := startRegistry(t)
	// One connection: the transport returns the first request's connection to its pool after the
	// response, and without the limit the second request may dial a new one before it is back.
	client := r.clients["admin"].(*http.Transport).Clone()
	client.MaxConnsPerHost = 1
	collect := func() (status int, reused bool, closed bool) {
		t.Helper()
		trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused = info.Reused }}
		req, err := http.NewRequestWithContext(httptrace.WithClientTrace(t.Context(), trace), http.MethodPost, "https://"+r.Host+registry.GCPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		// The transport keeps a connection for the next request only once its body was read to the
		// end.
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode, reused, resp.Close
	}
	if status, _, _ := collect(); status != http.StatusOK {
		t.Fatalf("the admin's collection: %d", status)
	}
	otherCA, err := pki.NewClusterCA("lab", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := nodetrust.Write(r.Trust, otherCA.Certificate, trustlists.File{Cluster: "lab", NodeIssuer: r.NodeIssuer.Certificate}, ""); err != nil {
		t.Fatal(err)
	}
	status, reused, closed := collect()
	if status != http.StatusUnauthorized || !reused || !closed {
		t.Errorf("a write once the cluster CA is gone: %d, reused %v, closed %v; want 401 on the same connection, which closes", status, reused, closed)
	}
}

// TestNewNeedsCredentials refuses to start without the node's credential or its trust.
func TestNewNeedsCredentials(t *testing.T) {
	dir := t.TempDir()
	c := registry.Config{Storage: filepath.Join(dir, "storage"), Credentials: filepath.Join(dir, "credentials"), Trust: filepath.Join(dir, "trust")}
	if _, err := registry.New(t.Context(), c); err == nil || !strings.Contains(err.Error(), "the node's credential") {
		t.Errorf("New without files: %v", err)
	}
	now := time.Now()
	clusterCA, err := pki.NewClusterCA("lab", now)
	if err != nil {
		t.Fatal(err)
	}
	nodeIssuer, err := pki.NewNodeIssuer(clusterCA, "lab", now)
	if err != nil {
		t.Fatal(err)
	}
	node, err := pki.IssueNode(nodeIssuer, pki.NodeNames{CommonName: "n1"}, now)
	if err != nil {
		t.Fatal(err)
	}
	c = registrytest.Files(t, filepath.Join(dir, "n1"), clusterCA, nodeIssuer, node, trustlists.File{})
	if err := os.Remove(filepath.Join(c.Trust, nodetrust.ClusterCAFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.New(t.Context(), c); err == nil || !strings.Contains(err.Error(), "the node's cluster CAs") {
		t.Errorf("New without the node's trust: %v", err)
	}
}
