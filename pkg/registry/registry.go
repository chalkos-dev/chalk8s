// Package registry is the cluster registry of chalkos-k8s: distribution's registry handlers with
// their filesystem storage, served over TLS with the node certificate. A certificate of the cluster
// CA reads, a node's or a client file's of any role; one of the admin role writes and deletes, and
// collects garbage, which runs on request alone: nothing deletes an image on its own. A certificate
// the node's revocation list or retired names refuse does neither, as chalkd refuses it. The
// registry reads the node's trust from the files chalkd keeps current at each request, so it
// follows a rotation of the cluster CA or a revocation without a restart. A certificate of a
// reader CA, another cluster's CA the ClusterRegistry names, a node's or a client's of any role,
// reads and does nothing else; the node's lists do not apply to it. A Unix socket on the node
// serves reads without a certificate, to whoever its file mode lets connect.
package registry

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/distribution/distribution/v3"
	"github.com/distribution/distribution/v3/configuration"
	"github.com/distribution/distribution/v3/registry/handlers"
	"github.com/distribution/distribution/v3/registry/storage"
	storagedriver "github.com/distribution/distribution/v3/registry/storage/driver"
	"github.com/distribution/distribution/v3/registry/storage/driver/factory"
	// The filesystem driver alone, which registers itself with the factory.
	_ "github.com/distribution/distribution/v3/registry/storage/driver/filesystem"
	"github.com/sirupsen/logrus"

	"github.com/chalkos-dev/chalkos/pkg/nodetrust"
	"github.com/chalkos-dev/chalkos/pkg/pki"

	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/clusterregistry"
)

// GCPath is where an admin's POST, or one over the socket, collects garbage.
const GCPath = clusterregistry.GCPath

// WriteIdle is how long a write's body may send nothing before the registry ends the request, so
// that a stalled upload does not keep a collection waiting.
const WriteIdle = 5 * time.Minute

// GCResult is the answer to a collection.
type GCResult = clusterregistry.GCResult

// ErrCollecting is a collection asked for while another runs.
var ErrCollecting = errors.New("the registry is collecting garbage already")

// Config is where the registry keeps its images and finds the node's certificate and trust.
type Config struct {
	// Storage is the directory of the images.
	Storage string
	// Credentials holds the node's key and certificate, as a unit granted the pseudo-material
	// node gets them in $CREDENTIALS_DIRECTORY. The registry reads them once, at New: a renewal
	// gives the node a new key, and chalkd restarts the unit with it.
	Credentials string
	// Trust holds the node's public trust, nodetrust.Dir on a node: the cluster CAs client
	// certificates verify against, and the revocation list and retired names that refuse
	// certificates by name as chalkd does. The registry reads it at every request.
	Trust string
	// ReaderCAs is a PEM bundle of other clusters' CAs whose certificates may read; empty for none.
	ReaderCAs string
}

// Server is the registry, an http.Handler served with TLSConfig.
type Server struct {
	app       http.Handler
	driver    storagedriver.StorageDriver
	namespace distribution.Namespace
	storage   string
	// Every write holds writes for reading and a collection for writing; a write that finds it
	// held or wanted is refused rather than waiting for the collection.
	writes     sync.RWMutex
	collecting atomic.Bool
	cert       tls.Certificate
	// trust is the directory of the node's public trust.
	trust string
	// readers are the reader CAs; nil for none.
	readers *x509.CertPool
}

// New is the registry of c. Deletion is on, so explicit deletes work. No blob descriptor cache
// is configured, so a blob a collection removed is uploaded again rather than found in a cache.
func New(ctx context.Context, c Config) (*Server, error) {
	cert, err := nodetrust.Credential(c.Credentials)
	if err != nil {
		return nil, err
	}
	// The node's trust is read again at each request; one it cannot read now fails the start,
	// rather than every request after it.
	if _, err := nodetrust.Load(c.Trust); err != nil {
		return nil, err
	}
	var readers *x509.CertPool
	if strings.TrimSpace(c.ReaderCAs) != "" {
		if readers, err = pki.BundlePool(c.ReaderCAs); err != nil {
			return nil, fmt.Errorf("reader CAs: %w", err)
		}
	}
	cfg := &configuration.Configuration{
		Storage: configuration.Storage{
			"filesystem": configuration.Parameters{"rootdirectory": c.Storage},
			"delete":     configuration.Parameters{"enabled": true},
			// Removes uploads begun more than a week ago and never finished, once a day, as
			// distribution does by default; never an image.
			"maintenance": configuration.Parameters{"uploadpurging": map[any]any{
				"enabled": true, "age": "168h", "interval": "24h", "dryrun": false,
			}},
		},
	}
	// Signs the state of uploads in progress, which one process alone serves.
	cfg.HTTP.Secret = rand.Text()
	// The limits distribution's config parser defaults to, which a config built in Go lacks: a
	// catalog of at most 0 entries refuses every client that asks for a page size.
	cfg.Catalog.MaxEntries = 1000
	cfg.Tags.MaxTags = 1000
	app := handlers.NewApp(ctx, cfg)
	// The collection's own view of the storage, which the app keeps to itself.
	driver, err := factory.Create(ctx, "filesystem", map[string]any{"rootdirectory": c.Storage})
	if err != nil {
		return nil, err
	}
	namespace, err := storage.NewRegistry(ctx, driver, storage.EnableDelete)
	if err != nil {
		return nil, err
	}
	return &Server{app: app, driver: driver, namespace: namespace, storage: c.Storage, cert: *cert, trust: c.Trust, readers: readers}, nil
}

// TLSConfig serves the node certificate over HTTP/2 or HTTP/1.1 and asks a client for its
// certificate, which each request verifies against the node's trust of that moment. A client
// without one completes the handshake, and ServeHTTP refuses its requests with an answer that
// says why.
func (s *Server) TLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{s.cert},
		ClientAuth:   tls.RequestClientCert,
		NextProtos:   []string{"h2", "http/1.1"},
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == GCPath {
		s.serveCollect(w, r)
		return
	}
	if read(r) {
		if status, err := s.client(w, r, "reading", pki.RoleReader); err != nil {
			writeError(w, status, "DENIED", err.Error())
			return
		}
		s.serveRead(w, r)
		return
	}
	if status, err := s.client(w, r, "writing to", pki.RoleAdmin); err != nil {
		writeError(w, status, "DENIED", err.Error())
		return
	}
	if !s.writes.TryRLock() {
		writeError(w, http.StatusServiceUnavailable, "UNAVAILABLE", "the registry is collecting garbage; write again once it finished")
		return
	}
	defer s.writes.RUnlock()
	r.Body = idleBody{r.Body, http.NewResponseController(w)}
	s.app.ServeHTTP(w, r)
}

// read is whether r only reads: a GET or a HEAD.
func read(r *http.Request) bool {
	return r.Method == http.MethodGet || r.Method == http.MethodHead
}

// serveRead serves a read. containerd sends a host's Registry credentials to its mirror
// endpoints, which mean nothing here.
func (s *Server) serveRead(w http.ResponseWriter, r *http.Request) {
	r.Header.Del("Authorization")
	s.app.ServeHTTP(w, r)
}

// client refuses a request, which does what, without a certificate of the cluster CA that grants
// need: pki.RoleReader takes a node's or a client's of any role, pki.RoleAdmin a client's of the
// admin role alone. It verifies the certificate at the time of the request, against the node's
// trust as chalkd keeps it then, as chalkd does: a verification at the handshake would last as long
// as the client keeps the connection. On a failure the connection closes, so the client's next one
// takes a new handshake. pki.ClientRole makes a certificate of the node issuer a node's, whatever
// its Organization, so no node writes. A certificate the lists refuse, a revoked or retired node's
// or client's, does nothing. A read whose certificate does not verify against the cluster CAs is
// verified against the reader CAs, which the lists do not cover; a write never is.
func (s *Server) client(w http.ResponseWriter, r *http.Request, what string, need pki.Role) (int, error) {
	needs := what + " the registry needs a client certificate of the admin role"
	if need == pki.RoleReader {
		needs = what + " the registry needs a certificate of the cluster CA, a node's or a client file's, or of a reader CA"
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return http.StatusUnauthorized, errors.New(needs)
	}
	trust, err := nodetrust.Load(s.trust)
	if err != nil {
		return http.StatusInternalServerError, err
	}
	roots := x509.NewCertPool()
	for _, ca := range trust.ClusterCAs {
		roots.AddCert(ca)
	}
	chains, err := pki.VerifyClient(r.TLS.PeerCertificates, roots, time.Now())
	if err != nil && need == pki.RoleReader && s.readers != nil {
		if _, rerr := pki.VerifyClient(r.TLS.PeerCertificates, s.readers, time.Now()); rerr == nil {
			return 0, nil
		}
	}
	if err != nil {
		w.Header().Set("Connection", "close")
		return http.StatusUnauthorized, fmt.Errorf("%s; this one does not verify: %w", needs, err)
	}
	if err := trust.Lists.Refuses(chains[0][0]); err != nil {
		w.Header().Set("Connection", "close")
		return http.StatusForbidden, fmt.Errorf("%s; this one is revoked: %w", needs, err)
	}
	role, ok := pki.ClientRole(chains)
	if !ok || !(role.Allows(need) || need == pki.RoleReader && role == pki.RoleNode) {
		return http.StatusForbidden, fmt.Errorf("%s, not of %q", needs, role)
	}
	return 0, nil
}

// Local serves a Unix socket on the node without a certificate: the socket's file mode decides
// who connects. It serves reads, the deletion of a manifest by its digest and a collection, as
// the cluster registry's operations ask for them through their hooks, and refuses uploads, which
// go over TLS with a client certificate of the admin role.
func (s *Server) Local() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case read(r):
			s.serveRead(w, r)
		case r.URL.Path == GCPath:
			s.collect(w, r)
		case r.Method == http.MethodDelete && manifestByDigest.MatchString(r.URL.Path):
			if !s.writes.TryRLock() {
				writeError(w, http.StatusServiceUnavailable, "UNAVAILABLE", "the registry is collecting garbage; delete again once it finished")
				return
			}
			defer s.writes.RUnlock()
			s.app.ServeHTTP(w, r)
		default:
			writeError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "the registry's socket serves reads, deletions of manifests by digest and collections; push over TLS with a client certificate of the admin role")
		}
	})
}

// manifestByDigest is the path of a manifest named by its digest.
var manifestByDigest = regexp.MustCompile(`^/v2/.+/manifests/sha256:[0-9a-f]{64}$`)

// idleBody ends a write whose client sends nothing for WriteIdle, which releases the collection
// that waits for it.
type idleBody struct {
	io.ReadCloser
	rc *http.ResponseController
}

func (b idleBody) Read(p []byte) (int, error) {
	_ = b.rc.SetReadDeadline(time.Now().Add(WriteIdle))
	return b.ReadCloser.Read(p)
}

func (s *Server) serveCollect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "collect garbage with POST")
		return
	}
	if status, err := s.client(w, r, "writing to", pki.RoleAdmin); err != nil {
		writeError(w, status, "DENIED", err.Error())
		return
	}
	s.collect(w, r)
}

// collect answers a request for a collection with the bytes it freed.
func (s *Server) collect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "collect garbage with POST")
		return
	}
	// A collection runs to its end once begun, also when the client goes away.
	freed, err := s.Collect(context.WithoutCancel(r.Context()))
	switch {
	case errors.Is(err, ErrCollecting):
		writeError(w, http.StatusConflict, "UNAVAILABLE", err.Error())
	case err != nil:
		writeError(w, http.StatusInternalServerError, "UNKNOWN", err.Error())
	default:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(GCResult{FreedBytes: freed})
	}
}

// Collect removes the blobs no manifest references and returns the bytes it freed. It keeps
// untagged manifests. It waits for the writes in flight, each of which ends after WriteIdle
// without data, refuses new ones while it runs, and leaves reads alone. Writes between requests
// are not held: a push whose blobs were uploaded before it and whose manifest comes after it
// fails on the missing blobs and is pushed again, and an upload begun before it and finished
// after it leaves a blob that the next collection frees unless a manifest references it.
func (s *Server) Collect(ctx context.Context) (int64, error) {
	if !s.collecting.CompareAndSwap(false, true) {
		return 0, ErrCollecting
	}
	defer s.collecting.Store(false)
	s.writes.Lock()
	defer s.writes.Unlock()
	// MarkAndSweep fails on a storage without the directories of repositories and blobs, which the
	// first push makes.
	for _, dir := range []string{"repositories", "blobs"} {
		if err := os.MkdirAll(filepath.Join(s.storage, "docker/registry/v2", dir), 0o700); err != nil {
			return 0, err
		}
	}
	before, err := usage(s.storage)
	if err != nil {
		return 0, err
	}
	if err := storage.MarkAndSweep(ctx, s.driver, s.namespace, storage.GCOpts{RemoveUntagged: false, Quiet: true}); err != nil {
		return 0, fmt.Errorf("collect garbage: %w", err)
	}
	after, err := usage(s.storage)
	if err != nil {
		return 0, err
	}
	return before - after, nil
}

// usage is the size of the regular files below dir, apart from uploads in progress, which the
// upload purger may remove while a collection runs.
func usage(dir string) (int64, error) {
	var n int64
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && d.Name() == "_uploads":
			return fs.SkipDir
		case !d.Type().IsRegular():
			return nil
		}
		info, err := d.Info()
		if err == nil {
			n += info.Size()
		}
		return err
	})
	return n, err
}

// writeError answers as the distribution spec's errors do.
func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]string{{"code": code, "message": message}}})
}

// QuietLogs has the process's logrus logger, which distribution's handlers log through, write
// warnings and errors alone, and of a request only that the registry failed it: anyone can make
// requests the registry refuses, a pull of an image it lacks is one, and containerd's mirror
// lookups make them all the time.
func QuietLogs() {
	logrus.SetLevel(logrus.WarnLevel)
	logrus.SetFormatter(quiet{logrus.StandardLogger().Formatter})
}

// quiet drops the lines of a request, which carry its ID, unless they report a status of 500 or
// above.
type quiet struct{ logrus.Formatter }

func (q quiet) Format(e *logrus.Entry) ([]byte, error) {
	if _, ok := e.Data["http.request.id"]; ok {
		if status, _ := e.Data["http.response.status"].(int); status < http.StatusInternalServerError {
			return nil, nil
		}
	}
	return q.Formatter.Format(e)
}

// ErrorLog is the http.Server's error log, written to w without the failed TLS handshakes, which
// anyone who connects can cause.
func ErrorLog(w io.Writer) *log.Logger {
	return log.New(handshakes{w}, "", 0)
}

type handshakes struct{ w io.Writer }

func (h handshakes) Write(p []byte) (int, error) {
	if bytes.HasPrefix(p, []byte("http: TLS handshake error")) {
		return len(p), nil
	}
	return h.w.Write(p)
}
