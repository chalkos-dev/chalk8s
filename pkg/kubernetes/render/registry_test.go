package render

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chalkos-dev/chalkos/pkg/config"
	"github.com/chalkos-dev/chalkos/pkg/pki"
	"github.com/chalkos-dev/chalkos/pkg/refusals"

	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/clusterregistry"
)

// registryInput is the input of the output k8s-registry: a ClusterRegistry of the spec, none when
// it is nil, and the Network 10-lan of the addresses.
func registryInput(spec map[string]any, addresses ...any) Input {
	docs := config.Documents{config.FromObject(map[string]any{
		"apiVersion": "networkd.chalkos.dev/v1alpha1", "kind": "Network", "metadata": map[string]any{"name": "10-lan"},
		"spec": map[string]any{"network": map[string]any{"address": addresses}},
	})}
	if spec != nil {
		docs = append(docs, config.FromObject(map[string]any{
			"apiVersion": "k8s.chalkos.dev/v1alpha1", "kind": "ClusterRegistry", "metadata": map[string]any{"name": "cluster"}, "spec": spec,
		}))
	}
	return Input{Node: "n1", Documents: docs}
}

// A node whose static address is an endpoint, spelled otherwise, gets the unit's port, its
// firewall table and the reader CAs, an empty file without any.
func TestRegistryServing(t *testing.T) {
	edge, err := pki.NewClusterCA("edge", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		readerCAs []any
		want      string
	}{
		"no reader CAs": {nil, ""},
		"a reader CA":   {[]any{edge.Certificate}, edge.Certificate},
	} {
		out := t.TempDir()
		spec := map[string]any{"mirrors": []any{"docker.io"}, "endpoints": []any{"fd00::11"}, "port": 5001}
		if tc.readerCAs != nil {
			spec["readerCAs"] = tc.readerCAs
		}
		in := registryInput(spec, "192.0.2.11/24", "fd00:0::11/64")
		if err := Registry(in, "0x04000000", out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for file, want := range map[string]string{
			"registry.env":   "PORT=5001\n",
			"registry.nft":   clusterregistry.Firewall(5001, "0x04000000"),
			"reader-cas.pem": tc.want,
		} {
			if got, err := os.ReadFile(filepath.Join(out, file)); err != nil || string(got) != want {
				t.Errorf("%s: %s = %q, %v; want %q", name, file, got, err, want)
			}
		}
	}
}

// A node that serves no endpoint, and one without a ClusterRegistry, get no file, so the unit
// does not start.
func TestRegistryElsewhere(t *testing.T) {
	for name, in := range map[string]Input{
		"elsewhere": registryInput(map[string]any{"mirrors": []any{"docker.io"}, "endpoints": []any{"fd00::11"}, "port": 5000}, "fd00::12/64"),
		"none":      registryInput(nil, "fd00::11/64"),
	} {
		out := t.TempDir()
		if err := Registry(in, "0x04000000", out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if entries, _ := os.ReadDir(out); len(entries) != 0 {
			t.Errorf("%s: rendered %v", name, entries)
		}
	}
}

// A host a repository path cannot start with, which the schema lets through, is refused as the
// ClusterRegistry's.
func TestRegistryRefuses(t *testing.T) {
	in := registryInput(map[string]any{"mirrors": []any{"a.-b"}, "endpoints": []any{"fd00::11"}, "port": 5000}, "fd00::11/64")
	err := Registry(in, "0x04000000", t.TempDir())
	r, ok := errors.AsType[*refusals.Error](err)
	if !ok || r.Kind != clusterregistry.Kind || r.Name != "cluster" || r.Path != "spec" {
		t.Fatalf("refused with %v", err)
	}
}
