// Package k8ssecretstest builds secrets files for tests: a fleet's core material with a cluster
// whose materials are those the k8s images declare, and the materials a node of it receives.
package k8ssecretstest

import (
	"encoding/base64"
	"slices"
	"testing"
	"time"

	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/k8ssecrets"
	nodev1 "github.com/chalkos-dev/chalkos/pkg/api/node/v1"
	"github.com/chalkos-dev/chalkos/pkg/clustersecrets"
	"github.com/chalkos-dev/chalkos/pkg/materials"
	"github.com/chalkos-dev/chalkos/pkg/pki"
	sdkflavor "github.com/chalkos-dev/chalkos/pkg/sdk/flavor"
	sdkmaterials "github.com/chalkos-dev/chalkos/pkg/sdk/materials"
)

// KubernetesDeclarations are the k8s images' secrets.json, as modules/k8s/secrets.nix declares it;
// the check declarations-fixture compares them with a built image's.
func KubernetesDeclarations() *materials.Declarations {
	ca := func(commonName string) materials.Material {
		return materials.Material{Type: materials.X509CA, Subject: &materials.Subject{CommonName: commonName}, Algorithm: "ecdsa-p256", Lifetime: "10y", Group: "cas"}
	}
	return &materials.Declarations{
		APIVersion: materials.APIVersion,
		Flavor:     "k8s",
		Materials: map[string]materials.Material{
			"ca":                ca("kubernetes"),
			"frontProxyCA":      ca("front-proxy-ca"),
			"etcdCA":            ca("etcd-ca"),
			"kubeletServingCA":  ca("kubelet-serving-ca"),
			"serviceAccountKey": {Type: materials.SigningKey, Algorithm: "ecdsa-p256"},
			"encryptionKey":     {Type: materials.NamedSymmetricKey, Bytes: 32, NameTemplate: "chalkos-{time}"},
		},
		Leaves: map[string]materials.LeafSpec{
			"kubeletClient": {
				From:     "ca",
				Subject:  materials.Subject{CommonName: "'system:node:' + node.name", Organizations: []string{"system:nodes"}},
				Usages:   []string{"client"},
				Lifetime: "1y",
			},
		},
		Shares: []materials.Share{
			{To: "role.coordinator", Key: []string{"ca", "frontProxyCA", "etcdCA", "kubeletServingCA", "serviceAccountKey", "encryptionKey", materials.NodeCA}},
			{To: "!role.coordinator", Trust: []string{"ca", "kubeletServingCA"}, Leaves: []string{"kubeletClient"}},
		},
	}
}

// Kubernetes is a secrets file with a Kubernetes cluster of the name, its node CA and its six
// materials as the Kubernetes images declare them, generated at now.
func Kubernetes(t testing.TB, cluster string, now time.Time) clustersecrets.Secrets {
	t.Helper()
	s, err := clustersecrets.Generate(now)
	if err != nil {
		t.Fatal(err)
	}
	AddKubernetes(t, &s, cluster, now)
	return s
}

// AddKubernetes adds a Kubernetes cluster of the name to the secrets, with its materials
// generated at now.
func AddKubernetes(t testing.TB, s *clustersecrets.Secrets, cluster string, now time.Time) {
	t.Helper()
	if _, err := s.Sync([]clustersecrets.ClusterDeclarations{{Name: cluster, Flavor: "k8s", Declarations: KubernetesDeclarations()}}, now); err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
}

// KubernetesSecrets are the Kubernetes view of a cluster's materials generated at now, as a
// Kubernetes share is cut from.
func KubernetesSecrets(t testing.TB, now time.Time) *k8ssecrets.KubernetesSecrets {
	t.Helper()
	k, err := k8ssecrets.Of(Kubernetes(t, "test", now), "test")
	if err != nil {
		t.Fatal(err)
	}
	return &k
}

// KubernetesMaterials are the materials a node of the kind and name receives, cut at now as the
// Kubernetes images' shares give them from the Kubernetes view k and the node CA.
func KubernetesMaterials(t testing.TB, k k8ssecrets.KubernetesSecrets, nodeCA pki.CertKey, kind, node string, now time.Time) *nodev1.Materials {
	t.Helper()
	s := clustersecrets.Secrets{Clusters: map[string]*clustersecrets.Cluster{"lab": {Flavor: "k8s"}}}
	s.SetNodeCA("lab", nodeCA)
	if err := SetKubernetes(&s, "lab", k); err != nil {
		t.Fatal(err)
	}
	n := sdkmaterials.Node{Name: node, Role: sdkflavor.Role{Names: []string{kind}}}
	if kind == "controlplane" {
		n.Role.Coordinator = true
	}
	ms, err := sdkmaterials.Cut(s, "lab", KubernetesDeclarations(), n, now)
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

// NodeCA is the node CA of the secrets' cluster: the one cluster they hold, or lab.
func NodeCA(t testing.TB, s clustersecrets.Secrets) pki.CertKey {
	t.Helper()
	cluster := "lab"
	if names := s.ClusterNames(); len(names) == 1 {
		cluster = names[0]
	}
	ca, err := s.NodeCAOf(cluster)
	if err != nil {
		t.Fatal(err)
	}
	return ca
}

// SetKubernetes writes the Kubernetes view k back into the cluster's materials of s, keeping each
// material's declaration digest and next value. A view read during a rotation's accept phase
// accepts the next value; that projection is not written back as accepted, since the next value
// still holds it. It changes the cluster s holds in place.
func SetKubernetes(s *clustersecrets.Secrets, cluster string, k k8ssecrets.KubernetesSecrets) error {
	c, err := s.ClusterOf(cluster)
	if err != nil {
		return err
	}
	if c.Materials == nil {
		c.Materials = map[string]*clustersecrets.Material{}
	}
	set := func(name string, t materials.Type, current clustersecrets.Value, accepted []clustersecrets.Value) {
		m := c.Materials[name]
		if m == nil {
			m = &clustersecrets.Material{Type: t}
			c.Materials[name] = m
		}
		if m.Next != nil {
			if eff, err := c.Effective(name); err == nil && len(eff.Accepted) > 0 {
				next := eff.Accepted[len(eff.Accepted)-1]
				accepted = slices.DeleteFunc(accepted, func(v clustersecrets.Value) bool {
					return v.Certificate == next.Certificate && v.PublicKey == next.PublicKey && v.Name == next.Name && v.Key == next.Key
				})
			}
		}
		m.Current, m.Accepted = current, accepted
	}
	for _, ca := range []struct {
		name     string
		ca       pki.CertKey
		accepted []string
	}{
		{"ca", k.CA, k.Accepted.CA}, {"frontProxyCA", k.FrontProxyCA, k.Accepted.FrontProxyCA},
		{"etcdCA", k.EtcdCA, k.Accepted.EtcdCA}, {"kubeletServingCA", k.KubeletServingCA, k.Accepted.KubeletServingCA},
	} {
		var accepted []clustersecrets.Value
		for _, a := range ca.accepted {
			accepted = append(accepted, clustersecrets.Value{Certificate: a})
		}
		set(ca.name, materials.X509CA, clustersecrets.Value{Certificate: ca.ca.Certificate, Key: ca.ca.Key}, accepted)
	}
	var accepted []clustersecrets.Value
	for _, a := range k.Accepted.ServiceAccountKeys {
		accepted = append(accepted, clustersecrets.Value{PublicKey: a})
	}
	set("serviceAccountKey", materials.SigningKey, clustersecrets.Value{Key: k.ServiceAccountKey}, accepted)
	accepted = nil
	for _, a := range k.Accepted.EncryptionKeys {
		accepted = append(accepted, clustersecrets.Value{Name: a.Name, Key: base64.StdEncoding.EncodeToString(a.Key)})
	}
	set("encryptionKey", materials.NamedSymmetricKey, clustersecrets.Value{Name: k.EncryptionKeyName, Key: base64.StdEncoding.EncodeToString(k.EncryptionKey)}, accepted)
	return nil
}
