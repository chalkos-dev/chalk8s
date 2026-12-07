package e2e

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chalkos-dev/chalkos/pkg/lab/labtest"
)

// bgpLab is the metadata.name of bgp-lab.yaml, by which chalklab keys the lab's state directory.
const bgpLab = "k8s-bgp"

// k1Address is the address of node0 on k1, which k1's FRR announces to r1.
const k1Address = "fd00:131::10/128"

// k1Session matches k1's session with r1 on enp0s3, established and under BFD, in the BGP block
// of chalkctl status k1.
var k1Session = regexp.MustCompile(`(?m)^\s*r1\s+enp0s3\s+Established\s+\S+\s+\d+\s+\d+\s+up\s*$`)

// r1Session matches r1's session with k1 on enp0s3, established, in r1's BGP block.
var r1Session = regexp.MustCompile(`(?m)^\s*default\s+k1\s+enp0s3\s+Established\s`)

// TestKubernetesBGP boots k1, a k8s node of 1536 MiB in no Kubernetes cluster, and r1, a
// chalkos-router router of 768 MiB, through chalklab. k1's BGPSpeaker and BGPPeer run an
// unnumbered session under BFD with r1 on the fabric: k1's status shows it established with BFD
// up, r1's too, r1 learns k1's node0 address, and k1 takes r1's default route.
func TestKubernetesBGP(t *testing.T) {
	labtest.RequireEnv(t, "CHALKLAB_CHALKLAB", "CHALKLAB_CHALKCTL", "CHALKLAB_SECRETS", "CHALKLAB_FIXTURES", "CHALKOS_K8S_IMAGE_DIR", "CHALKOS_K8S_ROUTER_IMAGE_DIR")
	dir := labtest.VMDir(t)
	fleet := filepath.Join(fixtures, "bgp.yaml")
	writableSecrets(t, dir, fleet, "bgp", "net")
	labtest.StartNTP(t)
	l := labtest.StartLab(t, dir, bgpLab, filepath.Join(fixtures, "bgp-lab.yaml"))
	state := filepath.Join(l.State, "chalkos.yaml")
	for name, session := range map[string]*regexp.Regexp{"k1": k1Session, "r1": r1Session} {
		labtest.WaitFor(t, 5*time.Minute, name+"'s BGP session established", func() error {
			out, err := labtest.ChalkctlAt(t, nil, state, "status", name)
			if err != nil {
				return err
			}
			if !session.MatchString(out) {
				return errors.New(out)
			}
			return nil
		})
	}
	labtest.WaitFor(t, 2*time.Minute, "r1's route to k1's node0", func() error {
		out, err := labtest.ChalkctlAt(t, nil, state, "router", "routes", "--cluster", "net", "--node", "r1", "--prefix", k1Address)
		if err != nil {
			return err
		}
		if !strings.Contains(out, "bgp") {
			return errors.New(out)
		}
		return nil
	})
	labtest.WaitFor(t, 2*time.Minute, "k1's default route from r1", func() error {
		out, err := labtest.ChalkctlAt(t, nil, state, "node", "diag", "k1", "bgp-route", "prefix=::/0")
		if err != nil {
			return err
		}
		if !strings.Contains(out, "best") {
			return errors.New(out)
		}
		return nil
	})
}
