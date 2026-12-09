package e2e

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/chalkos-dev/chalkos/pkg/lab/labtest"
)

// rotations rotates the service-account key, then the Kubernetes CAs, with chalkctl rotate,
// which runs every phase without a pause.
func (c *kubernetesCluster) rotations(t *testing.T) {
	c.rotateServiceAccountKey(t)
	c.rotateCAs(t)
}

// rotateServiceAccountKey rotates the service-account key: cp1 takes the accept, switch and
// refresh, the add-ons restart, and the finish waits for its guards, the token lifetime among
// them; --finish-now removes the old key without waiting it out. A token the old key signed is
// accepted until the finish and refused after it; one the new key signed is accepted.
func (c *kubernetesCluster) rotateServiceAccountKey(t *testing.T) {
	old := c.saToken(t)
	if err := c.tokenAuthenticates(t, old); err != nil {
		t.Fatalf("a token of the old key before the rotation: %v", err)
	}
	target := clusterName + "/serviceAccountKey"
	out, err := labtest.ChalkctlAt(t, nil, c.file, "rotate", target)
	if err != nil {
		t.Fatalf("rotate %s: %v\n%s", target, err, out)
	}
	for _, line := range []string{"components-current on cp1: OK", "restart-addons on cp1: OK", "the finish waits for", "  finishAfter: ", "--finish-now finishes it now."} {
		if !strings.Contains(out, line) {
			t.Errorf("rotate %s did not print %q:\n%s", target, line, out)
		}
	}
	if err := c.tokenAuthenticates(t, old); err != nil {
		t.Errorf("a token of the old key before the finish: %v", err)
	}
	out, err = labtest.ChalkctlAt(t, nil, c.file, "rotate", target, "--finish-now")
	if err != nil {
		t.Fatalf("rotate %s --finish-now: %v\n%s", target, err, out)
	}
	if !strings.Contains(out, "is finished") {
		t.Errorf("rotate %s --finish-now did not finish:\n%s", target, out)
	}
	labtest.WaitFor(t, 5*time.Minute, "the old key's token refused and the new key's accepted", func() error {
		if err := c.tokenAuthenticates(t, old); !apierrors.IsUnauthorized(err) {
			return fmt.Errorf("the old key's token: %v, want unauthorized", err)
		}
		return c.tokenAuthenticates(t, c.saToken(t))
	})
}

// rotateCAs rotates the Kubernetes CAs. A kubeconfig written before the rotation, which chalkctl
// records as derived from the Kubernetes CA, trusts the old CA alone; from the switch on the API
// server serves the new CA cross-signed by the old one, so the kubeconfig keeps reaching it. The
// finish waits for the kubeconfig and for the server pod, which read the old CA when it started;
// once the kubeconfig is written again and the pod deleted, --resume finishes the rotation, and
// the new kubeconfig reaches the API server.
func (c *kubernetesCluster) rotateCAs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kubeconfig")
	c.cs = c.adminClient(t, path)
	target := clusterName + "/cas"
	out, err := labtest.ChalkctlAt(t, nil, c.file, "rotate", target)
	if err != nil {
		t.Fatalf("rotate %s: %v\n%s", target, err, out)
	}
	for _, line := range []string{"restart-addons on cp1: OK", "renew-kubelet-serving on w1: OK", "the finish waits for", "  outputs: ", path,
		"podsTrustCA (pods-trust-ca on cp1): DENIED", "default/server", "--resume finishes the rotation"} {
		if !strings.Contains(out, line) {
			t.Errorf("rotate %s did not print %q:\n%s", target, line, out)
		}
	}
	if _, err := c.cs.Discovery().ServerVersion(); err != nil {
		t.Errorf("the kubeconfig of the old Kubernetes CA after the switch: %v", err)
	}
	if err := c.cs.CoreV1().Pods("default").Delete(t.Context(), "server", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	c.cs = c.adminClient(t, path)
	labtest.WaitFor(t, 5*time.Minute, "the finish of "+target, func() error {
		out, err := labtest.ChalkctlAt(t, nil, c.file, "rotate", target, "--resume")
		if err != nil {
			return fmt.Errorf("rotate %s --resume: %w\n%s", target, err, out)
		}
		if !strings.Contains(out, "is finished") {
			return errors.New(out)
		}
		return nil
	})
	labtest.WaitFor(t, 5*time.Minute, "the new kubeconfig reaching the API server", func() error {
		_, err := c.cs.Discovery().ServerVersion()
		return err
	})
}

// saToken requests a token of the default service account of the namespace default.
func (c *kubernetesCluster) saToken(t *testing.T) string {
	t.Helper()
	tr, err := c.cs.CoreV1().ServiceAccounts("default").CreateToken(t.Context(), "default", &authenticationv1.TokenRequest{}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return tr.Status.Token
}

// tokenAuthenticates asks the API server who the token is; an error is the API server's refusal.
func (c *kubernetesCluster) tokenAuthenticates(t *testing.T, token string) error {
	t.Helper()
	cfg := rest.AnonymousClientConfig(c.cfg)
	cfg.BearerToken = token
	cs, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return err
	}
	_, err = cs.AuthenticationV1().SelfSubjectReviews().Create(t.Context(), &authenticationv1.SelfSubjectReview{}, metav1.CreateOptions{})
	return err
}
