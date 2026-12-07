// Package k8ssecrets reads the k8s flavor's materials of a cluster from a secrets file as the
// Kubernetes code reads them: its four CAs, the service account key and the encryption key, with
// what each rotation still accepts besides.
package k8ssecrets

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode"

	"github.com/chalkos-dev/chalkos/pkg/clustersecrets"

	"github.com/chalkos-dev/chalkos/pkg/materials"
	"github.com/chalkos-dev/chalkos/pkg/pki"
)

// EncryptionKeySize is the size of the key the API server encrypts secrets at rest with
// (secretbox).
const EncryptionKeySize = 32

// flavorKubernetes is the flavor of the clusters whose materials the Kubernetes view reads.
const flavorKubernetes = "k8s"

// The Kubernetes flavor's materials, as its images declare them.
const (
	materialCA                = "ca"
	materialFrontProxyCA      = "frontProxyCA"
	materialEtcdCA            = "etcdCA"
	materialKubeletServingCA  = "kubeletServingCA"
	materialServiceAccountKey = "serviceAccountKey"
	materialEncryptionKey     = "encryptionKey"
)

// kubernetesMaterials are the Kubernetes flavor's materials and their types.
var kubernetesMaterials = map[string]materials.Type{
	materialCA:                materials.X509CA,
	materialFrontProxyCA:      materials.X509CA,
	materialEtcdCA:            materials.X509CA,
	materialKubeletServingCA:  materials.X509CA,
	materialServiceAccountKey: materials.SigningKey,
	materialEncryptionKey:     materials.NamedSymmetricKey,
}

// KubernetesSecrets are the secrets of a Kubernetes cluster's control plane, as the Kubernetes
// code reads them: a view over the cluster's materials, which Of reads and
// k8ssecretstest.SetKubernetes writes back.
type KubernetesSecrets struct {
	// CA issues the API server's certificate, the kubelets' client certificates and the clients'
	// certificates.
	CA pki.CertKey `json:"ca"`
	// FrontProxyCA issues the certificate the API server presents to aggregated API servers.
	FrontProxyCA pki.CertKey `json:"frontProxyCA"`
	// EtcdCA issues etcd's certificates and those of its clients.
	EtcdCA pki.CertKey `json:"etcdCA"`
	// KubeletServingCA issues the kubelets' serving certificates, which the API server alone
	// trusts.
	KubeletServingCA pki.CertKey `json:"kubeletServingCA"`
	// ServiceAccountKey signs service account tokens (ES256), PEM PKCS#8.
	ServiceAccountKey string `json:"serviceAccountKey"`
	// EncryptionKey encrypts secrets in etcd, under the name EncryptionKeyName, which ciphertexts
	// carry.
	EncryptionKey     []byte `json:"encryptionKey"`
	EncryptionKeyName string `json:"encryptionKeyName"`
	// Accepted holds what the components still trust besides the values above while one of them
	// rotates.
	Accepted KubernetesAccepted `json:"accepted,omitzero"`
}

// String names the CAs and never prints a key, so logging the secrets does not leak them.
func (k KubernetesSecrets) String() string {
	return fmt.Sprintf("k8ssecrets.KubernetesSecrets{ca: %v, frontProxyCA: %v, etcdCA: %v, kubeletServingCA: %v, serviceAccountKey: redacted, encryptionKey: redacted}",
		k.CA, k.FrontProxyCA, k.EtcdCA, k.KubeletServingCA)
}

// GoString redacts the secrets like String.
func (k KubernetesSecrets) GoString() string {
	return k.String()
}

// caSlot is one Kubernetes CA: the material that holds it, and where the CA and the certificates
// accepted besides it are kept.
type caSlot struct {
	field    string
	ca       *pki.CertKey
	accepted *[]string
}

// caSlots lists the Kubernetes CAs in the order the Kubernetes code names them.
func (k *KubernetesSecrets) caSlots() []caSlot {
	return []caSlot{
		{materialCA, &k.CA, &k.Accepted.CA},
		{materialFrontProxyCA, &k.FrontProxyCA, &k.Accepted.FrontProxyCA},
		{materialEtcdCA, &k.EtcdCA, &k.Accepted.EtcdCA},
		{materialKubeletServingCA, &k.KubeletServingCA, &k.Accepted.KubeletServingCA},
	}
}

// cas names the Kubernetes CAs, each with the prefix.
func (k *KubernetesSecrets) cas(prefix string) []pki.NamedCA {
	var cas []pki.NamedCA
	for _, slot := range k.caSlots() {
		cas = append(cas, pki.NamedCA{Name: prefix + slot.field, CA: *slot.ca})
	}
	return cas
}

// Validate checks that every CA is a CA certificate with its key and a key of its own, and the
// sizes of the keys, naming them as a Kubernetes share does.
func (k *KubernetesSecrets) Validate() error {
	return k.validate("kubernetes.")
}

func (k *KubernetesSecrets) validate(prefix string) error {
	cas := k.cas(prefix)
	for _, ca := range cas {
		if ca.CA == (pki.CertKey{}) {
			return fmt.Errorf("%s is missing", ca.Name)
		}
		if err := pki.ValidateCA(ca.CA); err != nil {
			return fmt.Errorf("%s: %w", ca.Name, err)
		}
	}
	if err := pki.RequireDistinctCAs(cas...); err != nil {
		return err
	}
	if _, err := pki.ParseECKey(k.ServiceAccountKey); err != nil {
		return fmt.Errorf("%s%s: %w", prefix, materialServiceAccountKey, err)
	}
	if len(k.EncryptionKey) != EncryptionKeySize {
		return fmt.Errorf("%s%s must be %d bytes", prefix, materialEncryptionKey, EncryptionKeySize)
	}
	return nil
}

// Of reads a Kubernetes cluster's materials as the Kubernetes code reads them.
func Of(s clustersecrets.Secrets, cluster string) (KubernetesSecrets, error) {
	c, err := s.ClusterOf(cluster)
	if err != nil {
		return KubernetesSecrets{}, err
	}
	// Each material is read as the nodes receive it: a rotation's next value is accepted in its
	// accept phase.
	get := func(name string) (*clustersecrets.Material, error) {
		if m, ok := c.Materials[name]; !ok || m == nil {
			return nil, fmt.Errorf("cluster %s holds no Kubernetes materials; generate them with chalkctl secrets sync --cluster %s", cluster, cluster)
		} else if m.Type != kubernetesMaterials[name] {
			return nil, fmt.Errorf("clusters.%s.materials.%s is %s; Kubernetes reads it as %s", cluster, name, m.Type, kubernetesMaterials[name])
		}
		m, err := c.Effective(name)
		return &m, err
	}
	var k KubernetesSecrets
	for _, slot := range k.caSlots() {
		m, err := get(slot.field)
		if err != nil {
			return KubernetesSecrets{}, err
		}
		*slot.ca = m.Current.CertKey()
		for _, a := range m.Accepted {
			*slot.accepted = append(*slot.accepted, a.Certificate)
		}
	}
	sa, err := get(materialServiceAccountKey)
	if err != nil {
		return KubernetesSecrets{}, err
	}
	k.ServiceAccountKey = sa.Current.Key
	for _, a := range sa.Accepted {
		k.Accepted.ServiceAccountKeys = append(k.Accepted.ServiceAccountKeys, a.PublicKey)
	}
	enc, err := get(materialEncryptionKey)
	if err != nil {
		return KubernetesSecrets{}, err
	}
	if k.EncryptionKey, err = base64.StdEncoding.DecodeString(enc.Current.Key); err != nil {
		return KubernetesSecrets{}, fmt.Errorf("clusters.%s.materials.%s: %w", cluster, materialEncryptionKey, err)
	}
	k.EncryptionKeyName = enc.Current.Name
	for _, a := range enc.Accepted {
		key, err := base64.StdEncoding.DecodeString(a.Key)
		if err != nil {
			return KubernetesSecrets{}, fmt.Errorf("clusters.%s.materials.%s: %w", cluster, materialEncryptionKey, err)
		}
		k.Accepted.EncryptionKeys = append(k.Accepted.EncryptionKeys, EncryptionKey{Name: a.Name, Key: key})
	}
	return k, nil
}

// KubernetesAccepted holds what the Kubernetes components still trust besides what issues or
// signs: CA certificates, service-account public keys (PEM) and encryption keys, which decrypt
// but no longer encrypt.
type KubernetesAccepted struct {
	CA                 []string        `json:"ca,omitempty"`
	FrontProxyCA       []string        `json:"frontProxyCA,omitempty"`
	EtcdCA             []string        `json:"etcdCA,omitempty"`
	KubeletServingCA   []string        `json:"kubeletServingCA,omitempty"`
	ServiceAccountKeys []string        `json:"serviceAccountKeys,omitempty"`
	EncryptionKeys     []EncryptionKey `json:"encryptionKeys,omitempty"`
}

// String counts what is accepted and never prints an encryption key.
func (a KubernetesAccepted) String() string {
	return fmt.Sprintf("k8ssecrets.KubernetesAccepted{ca: %d, frontProxyCA: %d, etcdCA: %d, kubeletServingCA: %d, serviceAccountKeys: %d, encryptionKeys: %v}",
		len(a.CA), len(a.FrontProxyCA), len(a.EtcdCA), len(a.KubeletServingCA), len(a.ServiceAccountKeys), a.EncryptionKeys)
}

// GoString redacts like String.
func (a KubernetesAccepted) GoString() string { return a.String() }

// EncryptionKey is a key the API server decrypts with, under the name its ciphertexts carry.
type EncryptionKey struct {
	Name string `json:"name"`
	Key  []byte `json:"key"`
}

// String names the key and never prints it.
func (k EncryptionKey) String() string {
	return fmt.Sprintf("k8ssecrets.EncryptionKey{name: %s, redacted}", k.Name)
}

// GoString redacts like String.
func (k EncryptionKey) GoString() string { return k.String() }

// Fingerprint identifies the key without revealing it: a hash of the key, apart from the hashes
// of certificates.
func (k EncryptionKey) Fingerprint() string {
	sum := sha256.Sum256(append([]byte("chalkos encryption key\x00"), k.Key...))
	return hex.EncodeToString(sum[:])
}

// ValidateAccepted checks what the Kubernetes components accept besides what issues or signs:
// certificates of CAs, P-256 public keys, and encryption keys of the right size under names of
// their own that the API server can tell apart. Without a service-account and an encryption key,
// as in a worker's share, it accepts CA certificates alone.
func (k KubernetesSecrets) ValidateAccepted() error {
	return k.validateAccepted("kubernetes.")
}

func (k KubernetesSecrets) validateAccepted(prefix string) error {
	for _, slot := range k.caSlots() {
		for i, c := range *slot.accepted {
			if err := pki.ValidateRoot(c); err != nil {
				return fmt.Errorf("%s%s.accepted[%d]: %w", prefix, slot.field, i, err)
			}
		}
	}
	if k.ServiceAccountKey == "" && len(k.EncryptionKey) == 0 {
		if len(k.Accepted.ServiceAccountKeys) > 0 || len(k.Accepted.EncryptionKeys) > 0 {
			return fmt.Errorf("%saccepted holds keys without the keys they are accepted besides", prefix)
		}
		return nil
	}
	signing, err := pki.ServiceAccountPublicKey(k.ServiceAccountKey)
	if err != nil {
		return fmt.Errorf("%s%s: %w", prefix, materialServiceAccountKey, err)
	}
	seen := map[string]bool{}
	for i, pub := range append([]string{signing}, k.Accepted.ServiceAccountKeys...) {
		fp, err := pki.PublicKeyFingerprint(pub)
		if err != nil {
			return fmt.Errorf("%s%s.accepted[%d]: %w", prefix, materialServiceAccountKey, i-1, err)
		}
		if seen[fp] {
			return fmt.Errorf("%s%s.accepted repeats a key", prefix, materialServiceAccountKey)
		}
		seen[fp] = true
	}
	names := map[string]bool{}
	for i, key := range k.EncryptionKeys() {
		if err := validKeyName(key.Name); err != nil {
			return fmt.Errorf("the encryption key %d: %w", i, err)
		}
		if names[key.Name] {
			return fmt.Errorf("two encryption keys are named %s; the API server tells them apart by name", key.Name)
		}
		names[key.Name] = true
		if len(key.Key) != EncryptionKeySize {
			return fmt.Errorf("the encryption key %s must be %d bytes", key.Name, EncryptionKeySize)
		}
	}
	return nil
}

// validKeyName checks a name the API server prefixes ciphertexts with,
// k8s:enc:secretbox:v1:<name>:, and that chalkctl prints: no colon, space or control character.
func validKeyName(name string) error {
	if name == "" || strings.ContainsFunc(name, func(r rune) bool { return r == ':' || unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("the name %q is empty or holds a colon, space or control character", name)
	}
	return nil
}

// EncryptionKeys are the keys the API server decrypts with, the one that encrypts first.
func (k KubernetesSecrets) EncryptionKeys() []EncryptionKey {
	return append([]EncryptionKey{{Name: k.EncryptionKeyName, Key: k.EncryptionKey}}, k.Accepted.EncryptionKeys...)
}

// ServiceAccountPublicKeys are the public keys the API server accepts tokens of, the signing
// key's first.
func (k KubernetesSecrets) ServiceAccountPublicKeys() ([]string, error) {
	pub, err := pki.ServiceAccountPublicKey(k.ServiceAccountKey)
	if err != nil {
		return nil, err
	}
	return append([]string{pub}, k.Accepted.ServiceAccountKeys...), nil
}

// CABundle is the Kubernetes CAs trusted, the one that issues first; FrontProxyCABundle,
// EtcdCABundle and KubeletServingCABundle are those of the front-proxy, etcd and kubelet serving
// CAs.
func (k KubernetesSecrets) CABundle() string {
	return trustBundle(k.CA, k.Accepted.CA)
}

func (k KubernetesSecrets) FrontProxyCABundle() string {
	return trustBundle(k.FrontProxyCA, k.Accepted.FrontProxyCA)
}

func (k KubernetesSecrets) EtcdCABundle() string {
	return trustBundle(k.EtcdCA, k.Accepted.EtcdCA)
}

func (k KubernetesSecrets) KubeletServingCABundle() string {
	return trustBundle(k.KubeletServingCA, k.Accepted.KubeletServingCA)
}

// trustBundle is the bundle of a CA that issues and the certificates accepted besides it, the
// issuing one first.
func trustBundle(ca pki.CertKey, accepted []string) string {
	return pki.Bundle(append([]string{ca.Certificate}, accepted...)...)
}
