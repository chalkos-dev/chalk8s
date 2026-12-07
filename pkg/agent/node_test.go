package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	kubernetestest "github.com/chalkos-dev/chalkos-k8s/pkg/agent/agenttest"
	"github.com/chalkos-dev/chalkos/pkg/config"
)

// testNode is an agent of a test node, whose Addon documents the test writes to addons.
type testNode struct {
	k      *side
	addons []config.Document
}

// bootstrapped is what a bootstrap answers: how many objects the control plane applied.
type bootstrapped struct{ Applied int }

// Bootstrap bootstraps the node as the bootstrap hook asks the agent to.
func (n *testNode) Bootstrap(ctx context.Context) (bootstrapped, error) {
	applied, err := (&Agent{k: n.k}).Bootstrap(ctx)
	return bootstrapped{applied}, err
}

// Status is the node's Kubernetes status, which the test fails without.
func (n *testNode) Status(t *testing.T) *Status {
	t.Helper()
	st, err := n.k.status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// Stop stops the agent's loops for good.
func (n *testNode) Stop() { n.k.stop() }

// kubernetesNode is the agent of a test node of the kind, with its materials when share is set,
// and hooks that reach no cluster.
func kubernetesNode(t *testing.T, kind string, share bool) *testNode {
	t.Helper()
	root := t.TempDir()
	paths := kubernetestest.Paths(root, filepath.Join(root, "state"))
	n := &testNode{}
	n.k = newSide(Options{
		Paths:       paths,
		ImageFile:   kubernetestest.ImageFile(paths),
		ClusterFile: kubernetestest.ClusterFile(root),
		Hooks: Hooks{
			Addons:            func() ([]config.Document, error) { return n.addons, nil },
			Objects:           kubernetestest.NoObjects,
			ControlPlane:      kubernetestest.AppliedAtOnce,
			Node:              kubernetestest.NodeReady,
			Pods:              kubernetestest.NoPods,
			EtcdEndpoints:     kubernetestest.NoEtcdEndpoints,
			ClusterAnswers:    kubernetestest.NoClusterAnswers,
			CheckControlPlane: kubernetestest.ControlPlaneCurrent,
			APIClient:         kubernetestest.EmptyAPIServer,
		},
	})
	t.Cleanup(n.Stop)
	kubernetestest.WriteNode(t, paths, kind, share)
	return n
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
