package agent

import (
	"net/netip"
	"net/url"
	"slices"
	"strings"

	k8s "github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes"
	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/etcd"
)

// SourceAddressDocs explains why a node connects to the other nodes from its node address, and
// how to make it.
const SourceAddressDocs = "https://k8s.chalkos.dev/how-it-works/networking/#nodes-connect-from-their-node-address"

// WrongSource is an address of another etcd member that the node reaches from a source address
// its certificates do not name. etcd refuses a peer's connection from such an address.
type WrongSource struct {
	// Peer is the member's name, or its ID and peer URLs while it has not started.
	Peer    string `json:"peer"`
	Address string `json:"address"`
	// Source is the address the kernel picks for the connection, and NodeAddress the node's
	// address of the family, "" when the node has none of it.
	Source      string `json:"source"`
	NodeAddress string `json:"nodeAddress"`
}

// wrongSources asks route, once for each address of the other members' peer URLs, which source
// the node would connect from, and returns the addresses whose source is none of own, the
// addresses the node's certificates name. nodeIPs are the node's addresses, one per family. The
// members at an address of own are the node's own, and an address without a route is left out:
// the node cannot reach it from any address.
func wrongSources(members []etcd.Member, own, nodeIPs []netip.Addr, route func(netip.Addr) (netip.Addr, error)) []WrongSource {
	var wrong []WrongSource
	for _, m := range members {
		for _, u := range m.PeerURLs {
			ip, ok := peerAddress(u)
			if !ok || slices.Contains(own, ip) {
				continue
			}
			src, err := route(ip)
			if err != nil || slices.Contains(own, src) {
				continue
			}
			w := WrongSource{Peer: m.String(), Address: ip.String(), Source: src.String()}
			if i := slices.IndexFunc(nodeIPs, func(a netip.Addr) bool { return a.Is4() == ip.Is4() }); i >= 0 {
				w.NodeAddress = nodeIPs[i].String()
			}
			wrong = append(wrong, w)
		}
	}
	return wrong
}

// peerAddress is the address of a peer URL; false when its host is a name.
func peerAddress(peerURL string) (netip.Addr, bool) {
	u, err := url.Parse(peerURL)
	if err != nil {
		return netip.Addr{}, false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return ip.Unmap(), err == nil
}

// initialMembers are the members of the initial cluster the node joined with, "name=url,...", as
// etcd's --initial-cluster gives them.
func initialMembers(initial string) []etcd.Member {
	var members []etcd.Member
	for entry := range strings.SplitSeq(initial, ",") {
		if name, u, ok := strings.Cut(entry, "="); ok {
			members = append(members, etcd.Member{Name: name, PeerURLs: []string{u}})
		}
	}
	return members
}

// wrongSources checks the source addresses towards the members, or, when the etcd member of a
// node that is joining listed none, towards those of the initial cluster it joins with: a member
// that cannot reach the others may never start. A node that joined left that cluster behind, so it
// finds nothing without members, as when the node's addresses cannot be read.
func (k *side) wrongSources(members []etcd.Member, joining bool) []WrongSource {
	if members == nil {
		if !joining {
			return nil
		}
		initial, err := k.state.ReadInitialCluster()
		if err != nil {
			return nil
		}
		members = initialMembers(initial)
	}
	n, err := k8s.ReadNode(k.state.NodeFile)
	if err != nil {
		return nil
	}
	if n.IPs, err = k.state.ReadNodeIPs(); err != nil {
		return nil
	}
	return wrongSources(members, n.CertificateIPs(), n.IPs, k.hooks.RouteSource)
}
