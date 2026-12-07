// Package e2e holds chalkos-k8s's end-to-end tests, which boot the k8s image in chalklab VMs
// through chalkos's harness, pkg/lab/labtest. chalkos.lib.e2eCheck runs them in the flake's checks
// with the variables the harness reads, CHALKOS_K8S_IMAGE_DIR, the image, and CHALKLAB_K8S_IMAGES,
// the container images the test's registry serves.
package e2e

import (
	"fmt"
	"os"
	"testing"

	"github.com/chalkos-dev/chalkos/pkg/lab/labtest"
)

// fixtures is a copy of CHALKLAB_FIXTURES, test/fixtures/lab, with the image linked where its
// fleet documents point.
var fixtures string

func TestMain(m *testing.M) {
	dir, cleanup, err := labtest.Setup()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fixtures = dir
	code := m.Run()
	cleanup()
	os.Exit(code)
}
