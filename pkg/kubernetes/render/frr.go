package render

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	frrrender "github.com/chalkos-dev/chalkos-router/pkg/frr/render"

	"github.com/chalkos-dev/chalkos-k8s/pkg/kubernetes/translate"
)

// The k8s flavor's BGP, which the output k8s-frr renders from the BGPSpeaker, BGPPeer and Node
// documents into FRR's config for chalkos-router's nixosModules.frr.
const (
	// bgpMaxPaths is how many equal paths to a prefix, such as a default route from two sessions,
	// zebra installs.
	bgpMaxPaths = 16
	// bgpConnectRetry is the seconds between FRR's attempts to open a session.
	bgpConnectRetry = 10
	// SpeakerFile is the marker the output k8s-frr holds when the node runs BGP, which FRR's units
	// need to start.
	SpeakerFile = "speaker"
	// BFDFile is the firewall table of the output k8s-bfd.
	BFDFile = "bfd.nft"
	// BFDTable is the nftables table, of the inet family, that BFDFile loads.
	BFDTable = "k8s-bfd"
)

// bgpLists are the lists every speaker's frr.conf holds: the default routes an import of default
// takes, and the empty AS path of the routes the node originates, which alone it announces.
const bgpLists = "ip prefix-list default-ipv4 seq 5 permit 0.0.0.0/0\n" +
	"ipv6 prefix-list default-ipv6 seq 5 permit ::/0\n" +
	"!\n" +
	"bgp as-path access-list local seq 5 permit ^$\n" +
	"!\n" +
	"route-map announce permit 10\n match as-path local\nexit\n"

// bgpImports are the route-maps of a peer's import: its default routes of a family, or nothing.
const bgpImports = "route-map import-ipv4 permit 10\n match ip address prefix-list default-ipv4\nexit\n" +
	"route-map import-ipv6 permit 10\n match ipv6 address prefix-list default-ipv6\nexit\n" +
	"route-map import-none deny 10\nexit\n" +
	"!\n"

// bgpDocument is a document of the input: its name and its spec.
type bgpDocument[T any] struct {
	Name string
	Spec T
}

type bgpSpeaker struct {
	ASN      uint32  `json:"asn"`
	RouterID *string `json:"routerID"`
	Export   struct {
		Interfaces []string `json:"interfaces"`
	} `json:"export"`
}

type bgpPeer struct {
	ASN        uint32   `json:"asn"`
	Address    *string  `json:"address"`
	Interfaces []string `json:"interfaces"`
	Password   *struct {
		SecretRef struct {
			Name string `json:"name"`
			Key  string `json:"key"`
		} `json:"secretRef"`
	} `json:"password"`
	BFD    bool   `json:"bfd"`
	Import string `json:"import"`
}

type bgpNode struct {
	NodeIP struct {
		Addresses []string `json:"addresses"`
	} `json:"nodeIP"`
}

// bgpSession is a BGPPeer as frr.conf runs it: its peer group, its address, unset for unnumbered
// sessions, and its password's placeholder, empty for none.
type bgpSession struct {
	group, password string
	address         netip.Addr
	spec            bgpPeer
}

// carries tells whether the session exchanges routes of the family: an unnumbered session and an
// IPv6 one bound to an interface carry both, IPv4 routes with IPv6 next hops; another carries
// its address's family alone.
func (s bgpSession) carries(family string) bool {
	switch {
	case !s.address.IsValid() || s.extendedNextHop():
		return true
	case s.address.Is4():
		return family == "ipv4"
	}
	return family == "ipv6"
}

// extendedNextHop tells whether the session to an IPv6 address carries IPv4 routes with IPv6 next
// hops, which FRR negotiates on an unnumbered session by itself. It does so on a session bound to
// an interface alone.
func (s bgpSession) extendedNextHop() bool {
	return s.address.Is6() && len(s.spec.Interfaces) == 1
}

// bgpInterface is an interface's name as frr.conf writes it, unquoted.
var bgpInterface = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`)

// bgpPeerName is a BGPPeer's name as its peer group takes it, which frr.service's fill reads
// with the same characters.
var bgpPeerName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)

// bgpInternalf is the error of a guard of what the Kubernetes flavor's schemas and rules refuse
// before chalkd renders.
func bgpInternalf(format string, args ...any) error {
	return fmt.Errorf("internal error: "+format+"; chalkd checks the config against the schemas and the rules before it renders", args...)
}

// decodeDocuments decodes the input's documents of the kind of k8s.chalkos.dev; a kind the input
// lacks has none.
func decodeDocuments[T any](in Input, kind string) ([]bgpDocument[T], error) {
	var docs []bgpDocument[T]
	for _, d := range in.Documents.Of(translate.API, kind) {
		var spec T
		if err := d.DecodeSpec(&spec); err != nil {
			return nil, fmt.Errorf("read %s: %w", d, err)
		}
		docs = append(docs, bgpDocument[T]{Name: d.Name, Spec: spec})
	}
	return docs, nil
}

// FRR writes the output k8s-frr into out: frr.conf, a BGP instance of the BGPSpeaker's AS with a
// peer group per BGPPeer, the connected routes of the speaker's export interfaces announced to
// every peer, and the default routes each peer's import takes. A password is a placeholder,
// @secret_<secret>.<key>@, that frr.service fills in from its credentials. With a BGPSpeaker it
// also writes the empty file speaker, without which FRR does not start: a node without one runs
// no BGP.
func FRR(in Input, out string) error {
	speakers, err := decodeDocuments[bgpSpeaker](in, "BGPSpeaker")
	if err != nil {
		return err
	}
	peers, err := decodeDocuments[bgpPeer](in, "BGPPeer")
	if err != nil {
		return err
	}
	nodes, err := decodeDocuments[bgpNode](in, "Node")
	if err != nil {
		return err
	}
	text, err := kubernetesFRRConfig(in.Node, speakers, peers, nodes)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, frrrender.File), []byte(text), 0o644); err != nil || len(speakers) == 0 {
		return err
	}
	return os.WriteFile(filepath.Join(out, SpeakerFile), nil, 0o644)
}

func kubernetesFRRConfig(node string, speakers []bgpDocument[bgpSpeaker], peers []bgpDocument[bgpPeer], nodes []bgpDocument[bgpNode]) (string, error) {
	var b strings.Builder
	frrrender.Header(&b, "chalkos-k8s render frr", node)
	switch {
	case len(speakers) == 0 && len(peers) > 0:
		return "", bgpInternalf("the config holds BGPPeer documents but no BGPSpeaker")
	case len(speakers) == 0:
		b.WriteString("end\n")
		return b.String(), nil
	case len(speakers) > 1:
		return "", bgpInternalf("the config holds %d BGPSpeaker documents; a node has one", len(speakers))
	}
	s := speakers[0].Spec
	routerID, err := bgpRouterID(s, nodes)
	if err != nil {
		return "", err
	}
	sessions := make([]bgpSession, 0, len(peers))
	// links are the interfaces the sessions run on, unnumbered or bound; unnumbered tells whether
	// a session is unnumbered.
	var links []string
	unnumbered := false
	for _, p := range peers {
		session, err := bgpSessionOf(p)
		if err != nil {
			return "", err
		}
		sessions = append(sessions, session)
		links = append(links, session.spec.Interfaces...)
		unnumbered = unnumbered || !session.address.IsValid()
	}
	b.WriteString(bgpLists)
	for i, iface := range s.Export.Interfaces {
		if !bgpInterface.MatchString(iface) {
			return "", bgpInternalf("BGPSpeaker %s: the export interface %q is no interface name", speakers[0].Name, iface)
		}
		fmt.Fprintf(&b, "route-map export permit %d\n match interface %s\nexit\n", 10*(i+1), iface)
	}
	b.WriteString(bgpImports)
	// The routes BGP installs take the Node's address of their family as their source, so that
	// the node reaches other nodes and the API's VIP from the address its certificates and the
	// kubelet name, and the answers come back to it. Without, the kernel takes the address of the
	// route's interface, which etcd refuses for a peer. The address is the node's own, such as
	// one on node0, which it holds before FRR starts.
	for _, src := range bgpSources(nodes) {
		family, ip := "ipv6", "ipv6"
		if src.Is4() {
			family, ip = "ipv4", "ip"
		}
		fmt.Fprintf(&b, "route-map source-%s permit 10\n set src %s\nexit\n%s protocol bgp route-map source-%s\n!\n", family, src, ip, family)
	}
	// bgpd turns router advertisements on for the links of unnumbered sessions, which find the
	// neighbour by them, and of extended next hops, which need none. They carry the prefixes of
	// the link's addresses as on-link, against a router that advertises them off-link so that
	// the hosts' traffic goes through it both ways. Without unnumbered sessions, no bgp
	// ipv6-auto-ra, ahead of the neighbours that turn them on, keeps the node from sending any;
	// with one, a lifetime of 0 keeps the hosts on the links from taking the node as their
	// default router.
	if links = slices.Compact(slices.Sorted(slices.Values(links))); unnumbered {
		for _, iface := range links {
			fmt.Fprintf(&b, "interface %s\n ipv6 nd ra-lifetime 0\nexit\n", iface)
		}
		b.WriteString("!\n")
	}
	fmt.Fprintf(&b, "router bgp %d\n bgp router-id %s\n no bgp default ipv4-unicast\n", s.ASN, routerID)
	if !unnumbered {
		b.WriteString(" no bgp ipv6-auto-ra\n")
	}
	for _, p := range sessions {
		g := p.group
		fmt.Fprintf(&b, " neighbor %s peer-group\n neighbor %s remote-as %d\n", g, g, p.spec.ASN)
		if p.password != "" {
			fmt.Fprintf(&b, " neighbor %s password %s\n", g, p.password)
		}
		if p.spec.BFD {
			fmt.Fprintf(&b, " neighbor %s bfd\n", g)
		}
		// networkd's SLAAC and DHCP addresses can have noprefixroute: their subnet
		// routes come from networkd, so zebra sees kernel routes, not connected ones.
		// Keep the single-hop TTL and interface binding, but let NHT use those routes.
		if p.address.IsValid() {
			fmt.Fprintf(&b, " neighbor %s disable-connected-check\n", g)
		}
		fmt.Fprintf(&b, " neighbor %s timers connect %d\n", g, bgpConnectRetry)
		if p.extendedNextHop() {
			fmt.Fprintf(&b, " neighbor %s capability extended-nexthop\n", g)
		}
		if !p.address.IsValid() {
			for _, iface := range p.spec.Interfaces {
				fmt.Fprintf(&b, " neighbor %s interface peer-group %s\n", iface, g)
			}
			continue
		}
		fmt.Fprintf(&b, " neighbor %s peer-group %s\n", p.address, g)
		for _, iface := range p.spec.Interfaces {
			fmt.Fprintf(&b, " neighbor %s interface %s\n", p.address, iface)
		}
	}
	for _, family := range []string{"ipv4", "ipv6"} {
		fmt.Fprintf(&b, " !\n address-family %s unicast\n  redistribute connected route-map export\n  maximum-paths %d\n", family, bgpMaxPaths)
		for _, p := range sessions {
			if !p.carries(family) {
				continue
			}
			imports := "import-" + family
			if p.spec.Import == "none" {
				imports = "import-none"
			}
			fmt.Fprintf(&b, "  neighbor %s activate\n  neighbor %s route-map %s in\n  neighbor %s route-map announce out\n", p.group, p.group, imports, p.group)
		}
		b.WriteString(" exit-address-family\n")
	}
	b.WriteString("exit\n!\nend\n")
	return b.String(), nil
}

// bgpRouterID is the speaker's router ID, or the first IPv4 address of the Node's nodeIP.
func bgpRouterID(s bgpSpeaker, nodes []bgpDocument[bgpNode]) (netip.Addr, error) {
	if s.RouterID != nil {
		a, err := netip.ParseAddr(*s.RouterID)
		if err != nil || !a.Is4() {
			return netip.Addr{}, bgpInternalf("the BGPSpeaker's routerID %q is no IPv4 address", *s.RouterID)
		}
		return a, nil
	}
	for _, n := range nodes {
		for _, text := range n.Spec.NodeIP.Addresses {
			if a, err := netip.ParseAddr(text); err == nil && a.Is4() {
				return a, nil
			}
		}
	}
	return netip.Addr{}, bgpInternalf("the BGPSpeaker gives no routerID, and the Node no IPv4 address")
}

// bgpSources are the Node's first address of each family, IPv4 first: the sources of the
// routes BGP installs.
func bgpSources(nodes []bgpDocument[bgpNode]) []netip.Addr {
	var v4, v6 netip.Addr
	for _, n := range nodes {
		for _, text := range n.Spec.NodeIP.Addresses {
			a, err := netip.ParseAddr(text)
			switch {
			case err != nil:
			case a.Is4() && !v4.IsValid():
				v4 = a
			case a.Is6() && !v6.IsValid():
				v6 = a
			}
		}
	}
	var out []netip.Addr
	for _, a := range []netip.Addr{v4, v6} {
		if a.IsValid() {
			out = append(out, a)
		}
	}
	return out
}

// bgpSessionOf takes a BGPPeer, guarding what frr.conf writes of it unquoted: its name in the
// peer group's, its interfaces, its address and its password's Secret and key.
func bgpSessionOf(d bgpDocument[bgpPeer]) (bgpSession, error) {
	p := d.Spec
	what := "BGPPeer " + d.Name
	if !bgpPeerName.MatchString(d.Name) {
		return bgpSession{}, bgpInternalf("%s: the name is no peer group's name", what)
	}
	s := bgpSession{group: frrrender.PeerGroup(d.Name), spec: p}
	for _, iface := range p.Interfaces {
		if !bgpInterface.MatchString(iface) {
			return bgpSession{}, bgpInternalf("%s: %q is no interface name", what, iface)
		}
	}
	switch {
	case p.Address == nil && len(p.Interfaces) == 0:
		return bgpSession{}, bgpInternalf("%s names neither an address nor interfaces", what)
	case p.Address != nil:
		a, err := netip.ParseAddr(*p.Address)
		if err != nil || a.Zone() != "" || a.IsUnspecified() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsMulticast() {
			return bgpSession{}, bgpInternalf("%s: %q is no neighbour's address", what, *p.Address)
		}
		if len(p.Interfaces) > 1 {
			return bgpSession{}, bgpInternalf("%s names an address and %d interfaces; FRR binds one session to one", what, len(p.Interfaces))
		}
		s.address = a
	}
	if p.Import != "default" && p.Import != "none" {
		return bgpSession{}, bgpInternalf("%s: import %q is neither default nor none", what, p.Import)
	}
	if pw := p.Password; pw != nil {
		placeholder, err := frrrender.Password(pw.SecretRef.Name, pw.SecretRef.Key)
		if err != nil {
			return bgpSession{}, bgpInternalf("%s: the password's %w", what, err)
		}
		s.password = placeholder
	}
	return s, nil
}

// BFD writes the output k8s-bfd into out: bfd.nft, the table that marks BFD's single-hop control packets, UDP
// port 3784, with mark, which the NixOS firewall accepts: from each BGPPeer with bfd, by its
// address, on its interface when it names one, or on its interfaces for unnumbered sessions.
// Without a BGPSpeaker it writes nothing, as the node runs no FRR.
func BFD(in Input, mark, out string) error {
	speakers, err := decodeDocuments[bgpSpeaker](in, "BGPSpeaker")
	if err != nil || len(speakers) == 0 {
		return err
	}
	peers, err := decodeDocuments[bgpPeer](in, "BGPPeer")
	if err != nil {
		return err
	}
	var rules []string
	for _, p := range peers {
		s, err := bgpSessionOf(p)
		if err != nil {
			return err
		}
		if !s.spec.BFD {
			continue
		}
		var match []string
		if len(s.spec.Interfaces) > 0 {
			match = append(match, `iifname { "`+strings.Join(s.spec.Interfaces, `", "`)+`" }`)
		}
		switch {
		case s.address.Is4():
			match = append(match, "ip saddr "+s.address.String())
		case s.address.Is6():
			match = append(match, "ip6 saddr "+s.address.String())
		}
		rules = append(rules, fmt.Sprintf(`%s udp dport 3784 meta mark set meta mark | %s comment "BGPPeer %s"`, strings.Join(match, " "), mark, p.Name))
	}
	return os.WriteFile(filepath.Join(out, BFDFile), []byte(markTable(BFDTable, mark, rules)), 0o644)
}

// markTable is the nftables table, replaced in one transaction, whose rules set mark. Its input
// chain runs before the firewall's and first clears the mark, so only its rules set it; its clear
// chain runs after the firewall's, so the mark never outlives it.
func markTable(table, mark string, rules []string) string {
	clear := fmt.Sprintf("meta mark & %[1]s == %[1]s meta mark set meta mark ^ %[1]s", mark)
	var b strings.Builder
	fmt.Fprintf(&b, "table inet %[1]s\ndelete table inet %[1]s\ntable inet %[1]s {\n", table)
	b.WriteString("  chain input {\n    type filter hook input priority filter - 1; policy accept;\n    " + clear + "\n")
	for _, rule := range rules {
		b.WriteString("    " + rule + "\n")
	}
	b.WriteString("  }\n  chain clear {\n    type filter hook input priority filter + 1; policy accept;\n    " + clear + "\n  }\n}\n")
	return b.String()
}
