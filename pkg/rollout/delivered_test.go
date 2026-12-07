package rollout

import (
	"strings"
	"testing"

	k8s "github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes"
)

func contains(s, sub string) bool { return strings.Contains(s, sub) }

// The messages the kubelet gives a Node's Ready condition of False: its container network not
// ready, as on a cluster without a CNI, and its container runtime not ready.
const (
	networkNotReady = "container runtime network not ready: NetworkReady=false reason:NetworkPluginNotReady message:Network plugin returns error: cni plugin not initialized"
	runtimeNotReady = "container runtime not ready: RuntimeReady=false reason:RuntimeNotReady message:the runtime does not answer"
)

// A Node held back by its container network alone passes; any other cause, alone or besides the
// network, does not.
func TestNetworkOnly(t *testing.T) {
	for name, tc := range map[string]struct {
		reason, message string
		want            bool
	}{
		"the network alone":             {"KubeletNotReady", networkNotReady, true},
		"another cause":                 {"KubeletNotReady", runtimeNotReady, false},
		"the network and another cause": {"KubeletNotReady", "[" + runtimeNotReady + ", " + networkNotReady + "]", false},
		"not the kubelet's":             {"NodeStatusUnknown", networkNotReady, false},
		"no message":                    {"KubeletNotReady", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := networkOnly(tc.reason, tc.message); got != tc.want {
				t.Errorf("networkOnly = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestComponentsCurrent(t *testing.T) {
	for name, tc := range map[string]struct {
		status Components
		want   string
	}{
		"preparing": {Components{Kind: k8s.KindControlPlane, Phase: "preparing"}, ""},
		"not Ready": {Components{Kind: k8s.KindWorker, Phase: "joined", NodeReady: "False"}, "its Node is not Ready: False"},
		"waiting for a CNI": {Components{Kind: k8s.KindControlPlane, Phase: "bootstrapped", NodeReady: "False", NodeReadyReason: "KubeletNotReady", NodeReadyMessage: networkNotReady,
			ControlPlanePods: "current", ControlPlanePodsCurrent: true}, ""},
		"waiting for a CNI, pods behind": {Components{Kind: k8s.KindControlPlane, Phase: "bootstrapped", NodeReady: "False", NodeReadyReason: "KubeletNotReady", NodeReadyMessage: networkNotReady,
			ControlPlanePods: "kube-apiserver is not Ready"}, "its control plane: kube-apiserver is not Ready"},
		"not Ready for another reason": {Components{Kind: k8s.KindWorker, Phase: "joined", NodeReady: "False", NodeReadyReason: "KubeletNotReady", NodeReadyMessage: runtimeNotReady},
			"its Node is not Ready: False: " + runtimeNotReady},
		"pods behind": {Components{Kind: k8s.KindControlPlane, Phase: "bootstrapped", NodeReady: "True", ControlPlanePods: "kube-scheduler is not Ready"},
			"its control plane: kube-scheduler is not Ready"},
		"current":        {Components{Kind: k8s.KindControlPlane, Phase: "bootstrapped", NodeReady: "True", ControlPlanePods: "current", ControlPlanePodsCurrent: true}, ""},
		"a Ready worker": {Components{Kind: k8s.KindWorker, Phase: "joined", NodeReady: "True"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			err := ComponentsCurrent(tc.status)
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("err = %v, want none", err)
			case tc.want != "" && (err == nil || err.Error() != tc.want):
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
