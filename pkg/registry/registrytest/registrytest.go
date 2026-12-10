// Package registrytest serves pkg/registry on loopback for tests, with a node certificate of a
// cluster CA the test gives, as chalkd grants it, and the node's trust, as chalkd keeps it.
package registrytest

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chalkos-dev/chalkos/pkg/nodetrust"
	"github.com/chalkos-dev/chalkos/pkg/pki"
	"github.com/chalkos-dev/chalkos/pkg/trustlists"

	"github.com/chalkos-dev/chalkos-k8s/pkg/registry"
)

// Registry is a registry served over TLS on a loopback address.
type Registry struct {
	*registry.Server
	// Host is the registry's address and port, as image references name it.
	Host string
	// NodeIssuer issued the registry's node certificate.
	NodeIssuer pki.CertKey
	// Trust is the directory of the node's trust, which a test may write again.
	Trust string

	roots  *x509.CertPool
	server *httptest.Server
}

// Start serves a registry until the test ends: on ::1 with ipv6, else on 127.0.0.1, with a node
// certificate for both addresses and for ips from a node issuer of clusterCA, as a node serving the
// cluster registry at those endpoints has. wrap, when not nil, wraps the registry's handler, as a
// test that breaks or holds some requests does.
func Start(t testing.TB, clusterCA pki.CertKey, ipv6 bool, wrap func(http.Handler) http.Handler, ips ...net.IP) *Registry {
	t.Helper()
	return start(t, clusterCA, ipv6, wrap, trustlists.File{}, "", ips...)
}

// Options are what StartWith serves with.
type Options struct {
	// ReaderCAs is the registry's PEM bundle of reader CAs, as the unit loads it.
	ReaderCAs string
}

// StartWith is Start on 127.0.0.1 with o.
func StartWith(t testing.TB, clusterCA pki.CertKey, o Options) *Registry {
	t.Helper()
	return start(t, clusterCA, false, nil, trustlists.File{}, o.ReaderCAs)
}

// StartTrusting is Start on 127.0.0.1 with the lists of the node's trust, which refuse
// certificates.
func StartTrusting(t testing.TB, clusterCA pki.CertKey, lists trustlists.File) *Registry {
	t.Helper()
	return start(t, clusterCA, false, nil, lists, "")
}

func start(t testing.TB, clusterCA pki.CertKey, ipv6 bool, wrap func(http.Handler) http.Handler, lists trustlists.File, readerCAs string, ips ...net.IP) *Registry {
	t.Helper()
	now := time.Now()
	nodeIssuer, err := pki.NewNodeIssuer(clusterCA, "lab", now)
	if err != nil {
		t.Fatal(err)
	}
	names := pki.NodeNames{CommonName: "registry", IPs: append([]net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}, ips...)}
	cert, err := pki.IssueNode(nodeIssuer, names, now)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c := Files(t, dir, clusterCA, nodeIssuer, cert, lists)
	c.ReaderCAs = readerCAs
	r := &Registry{NodeIssuer: nodeIssuer, Trust: c.Trust, roots: x509.NewCertPool()}
	r.roots.AppendCertsFromPEM([]byte(clusterCA.Certificate))
	if r.Server, err = registry.New(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	var h http.Handler = r.Server
	if wrap != nil {
		h = wrap(h)
	}
	r.server = httptest.NewUnstartedServer(h)
	if ipv6 {
		l, err := net.Listen("tcp", "[::1]:0")
		if err != nil {
			t.Fatal(err)
		}
		r.server.Listener.Close()
		r.server.Listener = l
	}
	r.server.EnableHTTP2 = true
	r.server.TLS = r.TLSConfig()
	r.server.Config.ErrorLog = registry.ErrorLog(os.Stderr)
	r.server.StartTLS()
	t.Cleanup(r.Close)
	r.Host = r.server.Listener.Addr().String()
	return r
}

// Files writes the node's credentials and trust below dir, as chalkd grants and keeps them for a
// node of nodeIssuer with the certificate cert, and returns the registry's config of them, which
// stores below dir too.
func Files(t testing.TB, dir string, clusterCA, nodeIssuer, cert pki.CertKey, lists trustlists.File) registry.Config {
	t.Helper()
	c := registry.Config{Storage: filepath.Join(dir, "storage"), Credentials: filepath.Join(dir, "credentials"), Trust: filepath.Join(dir, "trust")}
	if err := os.MkdirAll(c.Credentials, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{nodetrust.CertificateCredential: cert.Certificate, nodetrust.KeyCredential: cert.Key} {
		if err := os.WriteFile(filepath.Join(c.Credentials, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	lists.Cluster, lists.NodeIssuer = "lab", nodeIssuer.Certificate
	if err := nodetrust.Write(c.Trust, clusterCA.Certificate, lists, cert.Certificate); err != nil {
		t.Fatal(err)
	}
	return c
}

// Transport reaches the registry trusting the cluster CA, presenting client when it is not nil.
func (r *Registry) Transport(t testing.TB, client *pki.CertKey) *http.Transport {
	t.Helper()
	config := &tls.Config{RootCAs: r.roots}
	if client != nil {
		pair, err := tls.X509KeyPair([]byte(client.Certificate), []byte(client.Key))
		if err != nil {
			t.Fatal(err)
		}
		config.Certificates = []tls.Certificate{pair}
	}
	return &http.Transport{TLSClientConfig: config}
}

// Close stops serving.
func (r *Registry) Close() { r.server.Close() }
