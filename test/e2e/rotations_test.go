package e2e

import (
	"fmt"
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

// rotations rotates the service-account key with chalkctl rotate: cp1 takes the accept, switch
// and refresh, the add-ons restart, and the rotation stops before its finish; --finish --now removes the old key
// without waiting the token lifetime out. A token the old key signed is accepted until the finish
// and refused after it; one the new key signed is accepted.
func (c *kubernetesCluster) rotations(t *testing.T) {
	old := c.saToken(t)
	if err := c.tokenAuthenticates(t, old); err != nil {
		t.Fatalf("a token of the old key before the rotation: %v", err)
	}
	target := clusterName + "/serviceAccountKey"
	out, err := labtest.ChalkctlAt(t, nil, c.fleet, "rotate", target)
	if err != nil {
		t.Fatalf("rotate %s: %v\n%s", target, err, out)
	}
	for _, line := range []string{"components-current on cp1: OK", "restart-addons on cp1: OK", "Remove the old value with chalkctl rotate lab/serviceAccountKey --finish."} {
		if !strings.Contains(out, line) {
			t.Errorf("rotate %s did not print %q:\n%s", target, line, out)
		}
	}
	if err := c.tokenAuthenticates(t, old); err != nil {
		t.Errorf("a token of the old key before the finish: %v", err)
	}
	out, err = labtest.ChalkctlAt(t, nil, c.fleet, "rotate", target, "--finish", "--now")
	if err != nil {
		t.Fatalf("rotate %s --finish --now: %v\n%s", target, err, out)
	}
	if !strings.Contains(out, "is finished") {
		t.Errorf("rotate %s --finish --now did not finish:\n%s", target, out)
	}
	labtest.WaitFor(t, 5*time.Minute, "the old key's token refused and the new key's accepted", func() error {
		if err := c.tokenAuthenticates(t, old); !apierrors.IsUnauthorized(err) {
			return fmt.Errorf("the old key's token: %v, want unauthorized", err)
		}
		return c.tokenAuthenticates(t, c.saToken(t))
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
