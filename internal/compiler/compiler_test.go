package compiler

import (
	"fmt"
	"net"
	"strings"
	"testing"

	"easy42/internal/config"
	"easy42/internal/crypto"
)

func TestDeriveIPv6LinkLocal(t *testing.T) {
	addr, err := DeriveIPv6LinkLocal("192.168.100.10")
	if err != nil {
		t.Fatalf("DeriveIPv6LinkLocal failed: %v", err)
	}

	// 192.168 -> c0a8, 100.10 -> 640a
	if addr != "fe80::c0a8:640a/64" {
		t.Fatalf("Expected fe80::c0a8:640a/64, got %s", addr)
	}

	addrOnly, err := DeriveIPv6LinkLocalAddressOnly("192.168.100.10")
	if err != nil {
		t.Fatalf("DeriveIPv6LinkLocalAddressOnly failed: %v", err)
	}
	if addrOnly != "fe80::c0a8:640a" {
		t.Fatalf("Expected fe80::c0a8:640a, got %s", addrOnly)
	}

	// Test linkIndex encoding in upper IID bits (must not collide with adjacent IPv4 nodes)
	addrIdx1, err := DeriveIPv6LinkLocal("192.168.100.10", 1)
	if err != nil {
		t.Fatalf("DeriveIPv6LinkLocal(idx=1) failed: %v", err)
	}
	if addrIdx1 != "fe80::1:c0a8:640a/64" {
		t.Fatalf("Expected fe80::1:c0a8:640a/64, got %s", addrIdx1)
	}

	addrIdx2, err := DeriveIPv6LinkLocalAddressOnly("192.168.100.10", 2)
	if err != nil {
		t.Fatalf("DeriveIPv6LinkLocalAddressOnly(idx=2) failed: %v", err)
	}
	if addrIdx2 != "fe80::2:c0a8:640a" {
		t.Fatalf("Expected fe80::2:c0a8:640a, got %s", addrIdx2)
	}

	// Ensure adjacent node IPv4 (.11, idx=0) never collides with (.10, idx=1)
	adjacentNodeAddr, err := DeriveIPv6LinkLocal("192.168.100.11")
	if err != nil {
		t.Fatalf("DeriveIPv6LinkLocal(adjacent) failed: %v", err)
	}
	if adjacentNodeAddr == addrIdx1 {
		t.Fatalf("Expected adjacent node address %s to differ from linkIndex=1 address %s", adjacentNodeAddr, addrIdx1)
	}
}

func TestDerivePortFromIP(t *testing.T) {
	port1 := DerivePortFromIP("192.168.100.1")
	if port1 != 25532 {
		t.Fatalf("Expected port 25532 for 192.168.100.1, got %d", port1)
	}

	port2 := DerivePortFromIP("192.168.100.2")
	if port2 != 28389 {
		t.Fatalf("Expected port 28389 for 192.168.100.2, got %d", port2)
	}

	portEmpty := DerivePortFromIP("")
	if portEmpty != 20000 {
		t.Fatalf("Expected port 20000 for empty IP, got %d", portEmpty)
	}

	if port1 < 20000 || port1 > 29999 || port2 < 20000 || port2 > 29999 {
		t.Fatalf("Port out of range 20000-29999")
	}
}

func TestDerivePortFromASN(t *testing.T) {
	port := DerivePortFromASN(4224420001)
	if port != 20001 {
		t.Fatalf("Expected port 20001, got %d", port)
	}

	port2 := DerivePortFromASN(4224425182)
	if port2 != 25182 {
		t.Fatalf("Expected port 25182, got %d", port2)
	}
}

func TestResolvePeerEndpoint(t *testing.T) {
	nodeA := &config.Node{
		Name: "node-a",
		ASN:  4224420001,
		IP:   "192.168.100.1",
		Entrypoints: []config.Entrypoint{
			{
				IP:   "1.1.1.1",
				Tags: []string{"direct"},
			},
		},
	}

	nodeB := &config.Node{
		Name: "node-b",
		ASN:  4224420002,
		IP:   "192.168.100.2",
		Entrypoints: []config.Entrypoint{
			{
				IP:   "2.2.2.2",
				Tags: []string{"direct"},
			},
		},
	}

	ep, port := ResolvePeerEndpoint(nodeA, nodeB, nil)
	if ep != "2.2.2.2:25532" || port != 25532 {
		t.Fatalf("Expected 2.2.2.2:25532 / 25532, got %s / %d", ep, port)
	}

	// Test with explicit target listen port
	epCustom, portCustom := ResolvePeerEndpoint(nodeA, nodeB, nil, 33333)
	if epCustom != "2.2.2.2:33333" || portCustom != 33333 {
		t.Fatalf("Expected 2.2.2.2:33333 / 33333, got %s / %d", epCustom, portCustom)
	}

	// Test connecting to a node strictly under NAT (empty IP fallback NAT entrypoint)
	nodeNAT := &config.Node{
		Name: "node-nat",
		Host: "nat.example.com",
		ASN:  4224420003,
		IP:   "192.168.100.3",
		Entrypoints: []config.Entrypoint{
			{
				Tags: []string{"nat"},
			},
		},
	}

	epNAT, portNAT := ResolvePeerEndpoint(nodeA, nodeNAT, nil)
	if epNAT != "" || portNAT != 0 {
		t.Fatalf("Expected empty endpoint for NAT node, got %s / %d", epNAT, portNAT)
	}

	// Test from NAT node connecting to public node
	epFromNAT, portFromNAT := ResolvePeerEndpoint(nodeNAT, nodeA, nil)
	if epFromNAT != "1.1.1.1:20770" || portFromNAT != 20770 {
		t.Fatalf("Expected 1.1.1.1:20770 / 20770, got %s / %d", epFromNAT, portFromNAT)
	}

	// Test connecting to a node that has multiple entrypoints (e.g. ix with IP, direct without IP)
	// when nodeFrom has tag "direct" with IP. It must match tag "direct" and NOT fallback to "ix"
	nodeMulti := &config.Node{
		Name: "foobar",
		Host: "foobar.s.sagan.me",
		ASN:  4224420202,
		IP:   "192.168.110.202",
		Entrypoints: []config.Entrypoint{
			{
				IP:   "foobar.s.sagan.me",
				Tags: []string{"ix"},
				MTU:  1500,
			},
			{
				Tags: []string{"direct"},
			},
		},
	}
	nodeDirect := &config.Node{
		Name: "linode",
		Host: "linode.s.sagan.me",
		ASN:  4224420001,
		IP:   "192.168.110.1",
		Entrypoints: []config.Entrypoint{
			{
				IP:   "linode.s.sagan.me",
				Tags: []string{"direct"},
				MTU:  1520,
			},
			{
				Tags: []string{"nat"},
			},
		},
	}

	// linode connects to foobar: matched on "direct" where foobar has no IP -> empty endpoint!
	epLinodeTofoobar, portLtoG := ResolvePeerEndpoint(nodeDirect, nodeMulti, nil)
	if epLinodeTofoobar != "" || portLtoG != 0 {
		t.Fatalf("Expected empty endpoint for linode -> foobar on direct tag, got %s / %d", epLinodeTofoobar, portLtoG)
	}

	// foobar connects to linode: matched on "direct" where linode has IP -> linode endpoint!
	epfoobarToLinode, _ := ResolvePeerEndpoint(nodeMulti, nodeDirect, nil, 21182)
	if epfoobarToLinode != "linode.s.sagan.me:21182" {
		t.Fatalf("Expected linode.s.sagan.me:21182 for foobar -> linode, got %s", epfoobarToLinode)
	}
}

func TestGetDefaultWgTemplate(t *testing.T) {
	tmpl, err := GetDefaultWgTemplate()
	if err != nil {
		t.Fatalf("GetDefaultWgTemplate failed: %v", err)
	}
	if !strings.Contains(tmpl, "[Interface]") || !strings.Contains(tmpl, "[Peer]") {
		t.Fatalf("Expected Interface and Peer sections in default wg template, got:\n%s", tmpl)
	}
}

func TestGenerateWgConfigContentWithTemplate(t *testing.T) {
	nodeA := &config.Node{
		Name: "node-a",
		IP:   "192.168.100.1",
	}
	nodeB := &config.Node{
		Name: "node-b",
		IP:   "192.168.100.2",
	}
	endA := &config.LinkEnd{
		Name:       "node-a",
		ListenPort: 51820,
	}
	endB := &config.LinkEnd{
		Name:      "node-b",
		PublicKey: "peer-pub-key-123",
	}

	customTmpl := `# Custom WG config for {{ .self_node.Name }} -> {{ .peer_node.Name }}
[Interface]
ListenPort = {{ .listen_port }}
# Custom note: MTU is {{ .mtu }}

[Peer]
PublicKey = {{ .peer_public_key }}
AllowedIPs = {{ .allowed_ips }}
`
	rendered, err := GenerateWgConfigContentWithTemplate(customTmpl, nodeA, nodeB, endA, endB, nil)
	if err != nil {
		t.Fatalf("GenerateWgConfigContentWithTemplate failed: %v", err)
	}
	expectedHeader := "# Custom WG config for node-a -> node-b"
	if !strings.Contains(rendered, expectedHeader) {
		t.Fatalf("Expected %q, got:\n%s", expectedHeader, rendered)
	}
	if !strings.Contains(rendered, "ListenPort = 51820") {
		t.Fatalf("Expected ListenPort = 51820, got:\n%s", rendered)
	}
	if !strings.Contains(rendered, "PublicKey = peer-pub-key-123") {
		t.Fatalf("Expected PublicKey = peer-pub-key-123, got:\n%s", rendered)
	}
}

func TestGenerateWgConfigContent(t *testing.T) {
	nodeA := &config.Node{
		Name: "node-a",
		ASN:  4224420001,
		IP:   "192.168.100.1",
	}

	nodeB := &config.Node{
		Name: "node-b",
		ASN:  4224420002,
		IP:   "192.168.100.2",
		Entrypoints: []config.Entrypoint{
			{
				IP: "2.2.2.2",
			},
		},
	}

	vault := crypto.NewKeyVault()
	dek, _ := crypto.GenerateRandomBytes(32)
	_ = vault.Unlock(dek)

	kpA, _ := crypto.GenerateWgKeyPair()
	kpB, _ := crypto.GenerateWgKeyPair()

	encPrivA, _ := vault.EncryptField(kpA.PrivateKey)

	endA := &config.LinkEnd{
		Name:       "node-a",
		Interface:  "wg42node-b",
		PrivateKey: encPrivA,
		PublicKey:  kpA.PublicKey,
		ListenPort: 20002,
	}

	endB := &config.LinkEnd{
		Name:      "node-b",
		PublicKey: kpB.PublicKey,
	}

	conf, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, vault)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent failed: %v", err)
	}

	if !strings.Contains(conf, "[Interface]") || !strings.Contains(conf, "[Peer]") {
		t.Fatalf("Missing sections in generated config:\n%s", conf)
	}
	if !strings.Contains(conf, kpA.PrivateKey) {
		t.Fatalf("Private key not in config:\n%s", conf)
	}
	if !strings.Contains(conf, kpB.PublicKey) {
		t.Fatalf("Public key not in config:\n%s", conf)
	}
	if !strings.Contains(conf, "Table = off") {
		t.Fatalf("Table = off not in config:\n%s", conf)
	}
	if !strings.Contains(conf, "MTU = 1420") {
		t.Fatalf("MTU = 1420 not in config:\n%s", conf)
	}
	if !strings.Contains(conf, "2.2.2.2:25532") {
		t.Fatalf("Endpoint not correctly set in config:\n%s", conf)
	}

	// Test custom MTU
	endA.MTU = 1380
	confCustom, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, vault)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent with custom MTU failed: %v", err)
	}
	if !strings.Contains(confCustom, "MTU = 1380") {
		t.Fatalf("Expected custom MTU = 1380, got:\n%s", confCustom)
	}

	// Phantun wraps UDP as TCP and adds overhead, so the generated interface
	// MTU for an obfuscated end is reduced by 12 bytes.
	endA.Obfuscator = config.ObfuscatorPhantunClient
	confObfuscated, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, vault)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent with obfuscator failed: %v", err)
	}
	if !strings.Contains(confObfuscated, "MTU = 1368") {
		t.Fatalf("Expected obfuscated MTU = 1368, got:\n%s", confObfuscated)
	}

	endA.Obfuscator = config.ObfuscatorNone
	confNoObfuscator, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, vault)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent after disabling obfuscator failed: %v", err)
	}
	if !strings.Contains(confNoObfuscator, "MTU = 1380") {
		t.Fatalf("Expected MTU restored to 1380, got:\n%s", confNoObfuscator)
	}

	// Test UseIp = false vs true with domain endpoint
	origLookup := DefaultLookupIP
	defer func() { DefaultLookupIP = origLookup }()
	DefaultLookupIP = func(host string) ([]net.IP, error) {
		if host == "vpn.example.com" {
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		}
		return nil, fmt.Errorf("unknown host")
	}

	endA.Endpoint = "vpn.example.com:51820"
	endA.UseIp = false
	confDomain, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, vault)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent with domain failed: %v", err)
	}
	if !strings.Contains(confDomain, "Endpoint = vpn.example.com:51820") {
		t.Fatalf("Expected domain endpoint, got:\n%s", confDomain)
	}

	// Now set UseIp = true
	endA.UseIp = true
	confIP, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, vault)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent with UseIp failed: %v", err)
	}
	if !strings.Contains(confIP, "Endpoint = 93.184.216.34:51820") {
		t.Fatalf("Expected resolved IP endpoint 93.184.216.34:51820, got:\n%s", confIP)
	}
}

func TestGenerateWgConfigContent_Psk(t *testing.T) {
	vault := crypto.NewKeyVault()
	dek, _ := crypto.GenerateRandomBytes(32)
	_ = vault.Unlock(dek)

	kpA, _ := crypto.GenerateWgKeyPair()
	kpB, _ := crypto.GenerateWgKeyPair()
	pskRaw, _ := crypto.GenerateWgPsk()

	encPrivA, _ := vault.EncryptField(kpA.PrivateKey)
	encPsk, _ := vault.EncryptField(pskRaw)

	nodeA := &config.Node{Name: "node-a", IP: "10.0.0.1"}
	nodeB := &config.Node{Name: "node-b", IP: "10.0.0.2"}

	endA := &config.LinkEnd{Name: "node-a", PrivateKey: encPrivA}
	endB := &config.LinkEnd{Name: "node-b", PublicKey: kpB.PublicKey}

	// 1. Without PSK
	confNoPsk, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, vault)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent failed: %v", err)
	}
	if strings.Contains(confNoPsk, "PresharedKey") {
		t.Fatalf("Expected no PresharedKey in config, got:\n%s", confNoPsk)
	}

	// 2. With PSK via Link
	link := &config.Link{
		From: *endA,
		To:   *endB,
		Psk:  encPsk,
	}
	confWithLinkPsk, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, vault, link)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent with link failed: %v", err)
	}
	if !strings.Contains(confWithLinkPsk, fmt.Sprintf("PresharedKey = %s", pskRaw)) {
		t.Fatalf("Expected PresharedKey = %s, got:\n%s", pskRaw, confWithLinkPsk)
	}

	// 3. With PSK via LinkEnd
	endAWithPsk := &config.LinkEnd{Name: "node-a", PrivateKey: encPrivA, Psk: encPsk}
	confWithEndPsk, err := GenerateWgConfigContent(nodeA, nodeB, endAWithPsk, endB, vault)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent with LinkEnd PSK failed: %v", err)
	}
	if !strings.Contains(confWithEndPsk, fmt.Sprintf("PresharedKey = %s", pskRaw)) {
		t.Fatalf("Expected PresharedKey = %s, got:\n%s", pskRaw, confWithEndPsk)
	}
}

func TestGenerateWgConfigContent_PskDoesNotLeakAcrossLinks(t *testing.T) {
	vault := crypto.NewKeyVault()
	dek, _ := crypto.GenerateRandomBytes(32)
	_ = vault.Unlock(dek)

	kpA, _ := crypto.GenerateWgKeyPair()
	kpB, _ := crypto.GenerateWgKeyPair()
	kpC, _ := crypto.GenerateWgKeyPair()
	pskRaw, _ := crypto.GenerateWgPsk()
	encPsk, _ := vault.EncryptField(pskRaw)
	encPrivA, _ := vault.EncryptField(kpA.PrivateKey)
	encPrivB, _ := vault.EncryptField(kpB.PrivateKey)
	encPrivC, _ := vault.EncryptField(kpC.PrivateKey)

	nodeA := config.Node{Name: "node-a", IP: "10.0.0.1"}
	nodeB := config.Node{Name: "node-b", IP: "10.0.0.2"}
	nodeC := config.Node{Name: "node-c", IP: "10.0.0.3"}

	// A <-> B has PSK; A's end interface is named after B.
	linkAB := config.Link{
		From: config.LinkEnd{Name: "node-a", Interface: GetInterfaceName("node-b"), PrivateKey: encPrivA, PublicKey: kpA.PublicKey, Psk: encPsk},
		To:   config.LinkEnd{Name: "node-b", Interface: GetInterfaceName("node-a"), PrivateKey: encPrivB, PublicKey: kpB.PublicKey, Psk: encPsk},
		Psk:  encPsk,
	}
	// B <-> C has NO PSK; C's end interface is ALSO named after B (same as A's).
	linkBC := config.Link{
		From: config.LinkEnd{Name: "node-b", Interface: GetInterfaceName("node-c"), PrivateKey: encPrivB, PublicKey: kpB.PublicKey},
		To:   config.LinkEnd{Name: "node-c", Interface: GetInterfaceName("node-b"), PrivateKey: encPrivC, PublicKey: kpC.PublicKey},
	}
	cfg := &config.Config{
		Nodes: []config.Node{nodeA, nodeB, nodeC},
		Links: []config.Link{linkAB, linkBC},
	}

	// Same argument order as the engine: cfg first, then the link.
	confC, err := GenerateWgConfigContent(&nodeC, &nodeB, &linkBC.To, &linkBC.From, vault, cfg, &linkBC)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent failed: %v", err)
	}
	if strings.Contains(confC, "PresharedKey") {
		t.Fatalf("PSK from link A-B leaked into C's config for link B-C:\n%s", confC)
	}

	// Config-only lookup (no explicit link) must also resolve the correct link.
	confCNoLink, err := GenerateWgConfigContent(&nodeC, &nodeB, &linkBC.To, &linkBC.From, vault, cfg)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent failed: %v", err)
	}
	if strings.Contains(confCNoLink, "PresharedKey") {
		t.Fatalf("PSK from link A-B leaked into C's config (config lookup):\n%s", confCNoLink)
	}

	// The real PSK link still gets its key.
	confA, err := GenerateWgConfigContent(&nodeA, &nodeB, &linkAB.From, &linkAB.To, vault, cfg, &linkAB)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent failed: %v", err)
	}
	if !strings.Contains(confA, fmt.Sprintf("PresharedKey = %s", pskRaw)) {
		t.Fatalf("Expected PresharedKey on link A-B, got:\n%s", confA)
	}
}

func TestResolveEndpointToIP(t *testing.T) {
	origLookup := DefaultLookupIP
	defer func() { DefaultLookupIP = origLookup }()

	DefaultLookupIP = func(host string) ([]net.IP, error) {
		switch host {
		case "peer.example.org":
			return []net.IP{net.ParseIP("203.0.113.50")}, nil
		case "ipv6.example.org":
			return []net.IP{net.ParseIP("2001:db8::10")}, nil
		case "fail.example.org":
			return nil, fmt.Errorf("dns lookup failed")
		default:
			return nil, fmt.Errorf("host not found")
		}
	}

	// 1. Domain with IPv4 resolution
	res1 := ResolveEndpointToIP("peer.example.org:51820")
	if res1 != "203.0.113.50:51820" {
		t.Errorf("Expected 203.0.113.50:51820, got %s", res1)
	}

	// 2. Domain with IPv6 resolution
	res2 := ResolveEndpointToIP("ipv6.example.org:51820")
	if res2 != "[2001:db8::10]:51820" {
		t.Errorf("Expected [2001:db8::10]:51820, got %s", res2)
	}

	// 3. Already IPv4
	res3 := ResolveEndpointToIP("198.51.100.1:51820")
	if res3 != "198.51.100.1:51820" {
		t.Errorf("Expected 198.51.100.1:51820, got %s", res3)
	}

	// 4. Already IPv6
	res4 := ResolveEndpointToIP("[2001:db8::1]:51820")
	if res4 != "[2001:db8::1]:51820" {
		t.Errorf("Expected [2001:db8::1]:51820, got %s", res4)
	}

	// 5. DNS failure fallback
	res5 := ResolveEndpointToIP("fail.example.org:51820")
	if res5 != "fail.example.org:51820" {
		t.Errorf("Expected fail.example.org:51820, got %s", res5)
	}

	// 6. Empty endpoint
	res6 := ResolveEndpointToIP("")
	if res6 != "" {
		t.Errorf("Expected empty string, got %s", res6)
	}
}

func TestGetInterfaceName(t *testing.T) {
	// Internal peer (default or isExternal=false)
	// Max length 11 chars, prefix "wg42"
	if iface := GetInterfaceName("router1"); iface != "wg42router1" {
		t.Errorf("Expected wg42router1, got %s", iface)
	}
	if iface := GetInterfaceName("abcdefghijk"); iface != "wg42abcdefghijk" {
		t.Errorf("Expected wg42abcdefghijk, got %s", iface)
	}
	if iface := GetInterfaceName("abcdefghijklmno"); iface != "wg42abcdefghijk" {
		t.Errorf("Expected wg42abcdefghijk (truncated to 11 chars), got %s", iface)
	}
	if iface := GetInterfaceName("router1", false); iface != "wg42router1" {
		t.Errorf("Expected wg42router1, got %s", iface)
	}

	// External peer (isExternal=true)
	// Max length 10 chars, prefix "wg42-"
	if iface := GetInterfaceName("dn42peer", true); iface != "wg42-dn42peer" {
		t.Errorf("Expected wg42-dn42peer, got %s", iface)
	}
	if iface := GetInterfaceName("abcdefghij", true); iface != "wg42-abcdefghij" {
		t.Errorf("Expected wg42-abcdefghij, got %s", iface)
	}
	if iface := GetInterfaceName("abcdefghijklmno", true); iface != "wg42-abcdefghij" {
		t.Errorf("Expected wg42-abcdefghij (truncated to 10 chars), got %s", iface)
	}
	if iface := GetExternalInterfaceName("dn42peer"); iface != "wg42-dn42peer" {
		t.Errorf("Expected wg42-dn42peer, got %s", iface)
	}

	// Multiple link interface names with suffix
	if iface := GetInterfaceNameWithSuffix("bar", "1"); iface != "wg42bar1" {
		t.Errorf("Expected wg42bar1, got %s", iface)
	}
	if iface := GetInterfaceNameWithSuffix("bar", "2"); iface != "wg42bar2" {
		t.Errorf("Expected wg42bar2, got %s", iface)
	}
	// 11 chars peer name: truncated to 10 chars when suffix is 1 digit so total is <= 15 chars
	iface11 := GetInterfaceNameWithSuffix("abcdefghijk", "1")
	if iface11 != "wg42abcdefghij1" {
		t.Errorf("Expected wg42abcdefghij1, got %s", iface11)
	}
	if len(iface11) > 15 {
		t.Errorf("Interface name %s exceeds Linux 15 char limit: %d", iface11, len(iface11))
	}
	if iface := GetInterfaceNameWithSuffix("abcdefghijk", "2"); iface != "wg42abcdefghij2" {
		t.Errorf("Expected wg42abcdefghij2, got %s", iface)
	}
	// External peer with suffix
	if iface := GetInterfaceNameWithSuffix("peer", "1", true); iface != "wg42-peer1" {
		t.Errorf("Expected wg42-peer1, got %s", iface)
	}
	ifaceExt := GetInterfaceNameWithSuffix("abcdefghij", "1", true)
	if ifaceExt != "wg42-abcdefghi1" {
		t.Errorf("Expected wg42-abcdefghi1, got %s", ifaceExt)
	}
	if len(ifaceExt) > 15 {
		t.Errorf("External interface name %s exceeds Linux 15 char limit: %d", ifaceExt, len(ifaceExt))
	}

	// Long node name truncated to 15 chars
	if iface := GetInterfaceName("verylongnodename"); iface != "wg42verylongnod" {
		t.Errorf("Expected wg42verylongnod, got %s", iface)
	}
	if len(GetInterfaceName("verylongnodename")) != 15 {
		t.Errorf("Expected length 15, got %d", len(GetInterfaceName("verylongnodename")))
	}

	// Trailing hyphen conversion to valid name
	if iface := GetInterfaceName("verylongnode-name"); iface != "wg42verylongnod" {
		t.Errorf("Expected wg42verylongnod, got %s", iface)
	}
	// "alpha-beta--extra" -> prefix "wg42" + "alpha-beta-" (15 chars, ends with -) -> "wg42alpha-beta"
	if iface := GetInterfaceName("alpha-beta--extra"); iface != "wg42alpha-beta" {
		t.Errorf("Expected wg42alpha-beta, got %s", iface)
	}
	// External trailing hyphen: "tokyo-nod--peer" -> prefix "wg42-" + "tokyo-nod-" (15 chars) -> "wg42-tokyo-nod"
	if iface := GetInterfaceName("tokyo-nod--peer", true); iface != "wg42-tokyo-nod" {
		t.Errorf("Expected wg42-tokyo-nod, got %s", iface)
	}
	// All hyphens fallback
	if iface := GetInterfaceName("-----"); iface != "wg42node" {
		t.Errorf("Expected wg42node for all hyphens, got %s", iface)
	}
	if iface := GetInterfaceName("-----", true); iface != "wg42-peer" {
		t.Errorf("Expected wg42-peer for external all hyphens, got %s", iface)
	}

	// Suffix extraction
	if s := ExtractInterfaceSuffix("wg42bar", "bar"); s != "" {
		t.Errorf("Expected empty suffix for wg42bar, got %s", s)
	}
	if s := ExtractInterfaceSuffix("wg42bar1", "bar"); s != "1" {
		t.Errorf("Expected suffix '1' for wg42bar1, got %s", s)
	}
	if s := ExtractInterfaceSuffix("wg42bar2", "bar"); s != "2" {
		t.Errorf("Expected suffix '2' for wg42bar2, got %s", s)
	}
	if s := ExtractInterfaceSuffix("wg42abcdefghijk", "abcdefghijk"); s != "" {
		t.Errorf("Expected empty suffix for wg42abcdefghijk, got %s", s)
	}
	if s := ExtractInterfaceSuffix("wg42abcdefghij1", "abcdefghijk"); s != "1" {
		t.Errorf("Expected suffix '1' for wg42abcdefghij1, got %s", s)
	}
	if s := ExtractInterfaceSuffix("wg42-peer1", "peer", true); s != "1" {
		t.Errorf("Expected suffix '1' for wg42-peer1, got %s", s)
	}
}

func TestResolveLinkEndpointExternalNode(t *testing.T) {
	managedNode := &config.Node{
		Name: "dedirock",
		IP:   "192.168.110.203",
		Entrypoints: []config.Entrypoint{
			{
				IP:   "dedirock.s.sagan.me",
				Tags: []string{"default"},
				MTU:  1500,
			},
			{
				IP:   "us0.dn42.sagan.me",
				Tags: []string{"external"},
				MTU:  1500,
			},
		},
	}
	externalNode := &config.Node{
		Name:       "iedon-uk",
		IsExternal: true,
		Tags:       []string{"external"},
		Entrypoints: []config.Entrypoint{
			{
				IP:   "uk-lon.dn42.iedon.net",
				Tags: []string{"external"},
			},
		},
	}

	fromEnd := &config.LinkEnd{
		Name:       "dedirock",
		ListenPort: 22189,
		Endpoint:   "uk-lon.dn42.iedon.net:42569",
	}
	toEnd := &config.LinkEnd{
		Name:       "iedon-uk",
		ListenPort: 0,
		Endpoint:   "",
	}

	// 1. Managed node connects to external peer:
	epFrom := ResolveLinkEndpoint(managedNode, externalNode, fromEnd, toEnd)
	if epFrom != "uk-lon.dn42.iedon.net:42569" {
		t.Errorf("Expected dedirock's peer endpoint to be uk-lon.dn42.iedon.net:42569, got %s", epFrom)
	}

	// 2. External node connects to managed peer:
	epTo := ResolveLinkEndpoint(externalNode, managedNode, toEnd, fromEnd)
	if epTo != "us0.dn42.sagan.me:22189" {
		t.Errorf("Expected iedon-uk's peer endpoint to be us0.dn42.sagan.me:22189, got %s", epTo)
	}

	// 3. Even if toEnd.Endpoint was mistakenly set to the external peer's own endpoint:
	toEndCorrupted := &config.LinkEnd{
		Name:       "iedon-uk",
		ListenPort: 0,
		Endpoint:   "uk-lon.dn42.iedon.net:42569",
	}
	epToFixed := ResolveLinkEndpoint(externalNode, managedNode, toEndCorrupted, fromEnd)
	if epToFixed != "us0.dn42.sagan.me:22189" {
		t.Errorf("Expected iedon-uk's peer endpoint to be derived as us0.dn42.sagan.me:22189, got %s", epToFixed)
	}
}

func TestWgConfigHooks(t *testing.T) {
	nodeA := &config.Node{
		Name: "node-a",
		IP:   "192.168.100.1",
		ConfigHooks: []config.ConfigHook{
			{
				Type:    "wg.interface",
				Content: "DNS = 1.1.1.1\nFwMark = 51820",
			},
			{
				Type:    "wg.peer",
				Target:  "node-b",
				Content: "# Node B specific peer hook\nPersistentKeepalive = 15",
			},
			{
				Type:    "wg.peer",
				Target:  "other-node",
				Content: "# Should not match node-b",
			},
			{
				Type:    "wg.post",
				Content: "# Post script or external peer\n[Peer]\nPublicKey = extra-peer-pubkey\nAllowedIPs = 10.99.0.1/32",
			},
		},
	}
	nodeB := &config.Node{
		Name: "node-b",
		IP:   "192.168.100.2",
	}
	endA := &config.LinkEnd{
		Name:       "node-a",
		ListenPort: 51820,
	}
	endB := &config.LinkEnd{
		Name:      "node-b",
		PublicKey: "peer-b-pubkey",
	}

	conf, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, nil)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent failed: %v", err)
	}

	if !strings.Contains(conf, "DNS = 1.1.1.1") || !strings.Contains(conf, "FwMark = 51820") {
		t.Errorf("Expected wg.interface hook in config, got:\n%s", conf)
	}
	if !strings.Contains(conf, "# Node B specific peer hook") {
		t.Errorf("Expected matching wg.peer hook in config, got:\n%s", conf)
	}
	if strings.Contains(conf, "Should not match node-b") {
		t.Errorf("Did not expect unmatched wg.peer hook in config, got:\n%s", conf)
	}
	if !strings.Contains(conf, "PublicKey = extra-peer-pubkey") {
		t.Errorf("Expected wg.post hook in config, got:\n%s", conf)
	}
}

func TestWgConfigHooksRenderedAsTemplates(t *testing.T) {
	nodeA := &config.Node{
		Name: "node-a",
		IP:   "192.168.100.1",
		ConfigHooks: []config.ConfigHook{
			{
				Type:    "wg.interface",
				Content: "# Interface for {{ toUpper .self_node.name }}",
			},
			{
				Type:    "wg.peer",
				Content: "# Peer {{ .peer_node.name }} from {{ .self_node.ip }}",
			},
			{
				Type:    "wg.post",
				Content: `# Post {{ if .psk }}with psk{{ else }}without psk{{ end }}`,
			},
		},
	}
	nodeB := &config.Node{
		Name: "node-b",
		IP:   "192.168.100.2",
	}
	endA := &config.LinkEnd{
		Name:       "node-a",
		ListenPort: 51820,
	}
	endB := &config.LinkEnd{
		Name:      "node-b",
		PublicKey: "peer-b-pubkey",
	}

	conf, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, nil)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent failed: %v", err)
	}

	if !strings.Contains(conf, "# Interface for NODE-A") {
		t.Errorf("Expected wg.interface hook rendered with node data in:\n%s", conf)
	}
	if !strings.Contains(conf, "# Peer node-b from 192.168.100.1") {
		t.Errorf("Expected wg.peer hook rendered with node data in:\n%s", conf)
	}
	if !strings.Contains(conf, "# Post without psk") {
		t.Errorf("Expected wg.post hook rendered with context conditional in:\n%s", conf)
	}
}

func TestGenerateWgConfigContent_Fwmark(t *testing.T) {
	nodeA := &config.Node{Name: "node-a", IP: "192.168.100.1"}
	nodeB := &config.Node{Name: "node-b", IP: "192.168.100.2"}

	// 1. Unset fwmark -> no FwMark in config
	endA := &config.LinkEnd{Name: "node-a", ListenPort: 51820}
	endB := &config.LinkEnd{Name: "node-b", PublicKey: "peer-b-pubkey"}
	conf, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, nil)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent failed: %v", err)
	}
	if strings.Contains(conf, "FwMark =") {
		t.Errorf("Did not expect FwMark when unset, got:\n%s", conf)
	}

	// 2. Fwmark from NetworkPolicy
	customPolicy := config.NetworkPolicy{
		ID:     "pol-fw",
		Name:   "Policy with FwMark",
		Fwmark: "51820",
	}
	endA.Policy = "pol-fw"
	confWithPolicy, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, nil, []config.NetworkPolicy{customPolicy})
	if err != nil {
		t.Fatalf("GenerateWgConfigContent with policy failed: %v", err)
	}
	if !strings.Contains(confWithPolicy, "FwMark = 51820") {
		t.Errorf("Expected FwMark = 51820 from policy, got:\n%s", confWithPolicy)
	}

	// 3. LinkEnd defined Fwmark overwrites NetworkPolicy
	endA.Fwmark = "0xca64"
	confOverride, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, nil, []config.NetworkPolicy{customPolicy})
	if err != nil {
		t.Fatalf("GenerateWgConfigContent with override failed: %v", err)
	}
	if !strings.Contains(confOverride, "FwMark = 0xca64") {
		t.Errorf("Expected FwMark = 0xca64 from linkEnd override, got:\n%s", confOverride)
	}
	if strings.Contains(confOverride, "FwMark = 51820") {
		t.Errorf("Did not expect policy FwMark 51820 when overridden, got:\n%s", confOverride)
	}
}

func TestDeriveIPv4LinkLocal(t *testing.T) {
	// Test basic derivation of pair
	ip1 := "192.168.100.1"
	ip2 := "192.168.100.2"
	cidr1, cidr2, err := DeriveIPv4LinkLocal(ip1, ip2)
	if err != nil {
		t.Fatalf("DeriveIPv4LinkLocal failed: %v", err)
	}
	if !strings.HasPrefix(cidr1, "169.254.") || !strings.HasSuffix(cidr1, "/32") {
		t.Fatalf("Expected 169.254.X.X/32 format for cidr1, got: %s", cidr1)
	}
	if !strings.HasPrefix(cidr2, "169.254.") || !strings.HasSuffix(cidr2, "/32") {
		t.Fatalf("Expected 169.254.X.X/32 format for cidr2, got: %s", cidr2)
	}
	if cidr1 == cidr2 {
		t.Fatalf("Expected distinct pair addresses, got cidr1 == cidr2 (%s)", cidr1)
	}

	addrOnly1, addrOnly2, err := DeriveIPv4LinkLocalAddressOnly(ip1, ip2)
	if err != nil {
		t.Fatalf("DeriveIPv4LinkLocalAddressOnly failed: %v", err)
	}
	if addrOnly1+"/32" != cidr1 {
		t.Fatalf("Expected addrOnly1 + /32 == cidr1, got %s vs %s", addrOnly1, cidr1)
	}
	if addrOnly2+"/32" != cidr2 {
		t.Fatalf("Expected addrOnly2 + /32 == cidr2, got %s vs %s", addrOnly2, cidr2)
	}

	// Test determinism
	cidr1Repeat, cidr2Repeat, _ := DeriveIPv4LinkLocal(ip1, ip2)
	if cidr1 != cidr1Repeat || cidr2 != cidr2Repeat {
		t.Fatalf("Expected deterministic output: (%s, %s) != (%s, %s)", cidr1, cidr2, cidr1Repeat, cidr2Repeat)
	}

	// Test symmetry: swapping arguments returns the same addresses mapped to respective IPs
	rev1, rev2, _ := DeriveIPv4LinkLocal(ip2, ip1)
	if rev1 != cidr2 || rev2 != cidr1 {
		t.Fatalf("Expected symmetric IP mapping: got (%s, %s), expected (%s, %s)", rev1, rev2, cidr2, cidr1)
	}

	// Test link index variations
	cidr1Idx0, cidr2Idx0, _ := DeriveIPv4LinkLocal(ip1, ip2, 0)
	if cidr1 != cidr1Idx0 || cidr2 != cidr2Idx0 {
		t.Fatalf("Expected index 0 to match default: (%s, %s) != (%s, %s)", cidr1, cidr2, cidr1Idx0, cidr2Idx0)
	}
	cidr1Idx1, _, _ := DeriveIPv4LinkLocal(ip1, ip2, 1)
	if cidr1 == cidr1Idx1 {
		t.Fatalf("Expected index 1 to differ from index 0: %s", cidr1)
	}
	cidr1Idx2, _, _ := DeriveIPv4LinkLocal(ip1, ip2, 2)
	if cidr1Idx1 == cidr1Idx2 {
		t.Fatalf("Expected index 2 to differ from index 1: %s", cidr1Idx1)
	}

	// Test different IP yields different pair
	ip3 := "192.168.100.3"
	cidr1_3, _, err := DeriveIPv4LinkLocal(ip1, ip3)
	if err != nil {
		t.Fatalf("DeriveIPv4LinkLocal failed: %v", err)
	}
	if cidr1 == cidr1_3 {
		t.Fatalf("Expected different IP pair to yield different address, got %s", cidr1)
	}

	// Test CIDR stripping in input
	cidrWithMask1, cidrWithMask2, err := DeriveIPv4LinkLocal("192.168.100.1/24", "192.168.100.2/24")
	if err != nil {
		t.Fatalf("DeriveIPv4LinkLocal with mask failed: %v", err)
	}
	if cidrWithMask1 != cidr1 || cidrWithMask2 != cidr2 {
		t.Fatalf("Expected same output with or without mask: (%s, %s) != (%s, %s)", cidrWithMask1, cidrWithMask2, cidr1, cidr2)
	}

	// Test empty IP errors
	if _, _, err := DeriveIPv4LinkLocal("", ip2); err == nil {
		t.Fatalf("Expected error for empty IP")
	}
	if _, _, err := DeriveIPv4LinkLocal(ip1, ""); err == nil {
		t.Fatalf("Expected error for empty IP")
	}
}

func TestGenerateWgConfigContent_AssignIPv4(t *testing.T) {
	nodeA := &config.Node{
		Name: "node-a",
		IP:   "192.168.100.1",
	}
	nodeB := &config.Node{
		Name: "node-b",
		IP:   "192.168.100.2",
	}
	endA := &config.LinkEnd{
		Name:      "node-a",
		Interface: "wg42node-b",
	}
	endB := &config.LinkEnd{
		Name:      "node-b",
		Interface: "wg42node-a",
	}

	// 1. Without AssignIPv4
	confNoIPv4, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, nil, false)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent failed: %v", err)
	}
	if strings.Contains(confNoIPv4, "169.254.") {
		t.Errorf("Did not expect 169.254 address when AssignIPv4 is false, got:\n%s", confNoIPv4)
	}

	// 2. With AssignIPv4 = true via boolean arg
	confWithIPv4, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, nil, true)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent with AssignIPv4 failed: %v", err)
	}
	// Local address on nodeA is derived from pair of (nodeA.IP, nodeB.IP) (index 0)
	expectedLocal, expectedRemote, _ := DeriveIPv4LinkLocal(nodeA.IP, nodeB.IP, 0)

	if !strings.Contains(confWithIPv4, expectedLocal) {
		t.Errorf("Expected '%s' in WG conf, got:\n%s", expectedLocal, confWithIPv4)
	}
	if !strings.Contains(confWithIPv4, "Address = fe80:") {
		t.Errorf("Expected IPv6 link-local address still present in WG conf, got:\n%s", confWithIPv4)
	}

	// 3. With AssignIPv4 via *config.Link
	link := &config.Link{
		AssignIPv4: true,
		From:       *endA,
		To:         *endB,
	}
	confViaLink, err := GenerateWgConfigContent(nodeA, nodeB, endA, endB, nil, link)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent via Link failed: %v", err)
	}
	if !strings.Contains(confViaLink, expectedLocal) {
		t.Errorf("Expected '%s' via Link arg, got:\n%s", expectedLocal, confViaLink)
	}

	// 4. Multiple links between nodeA and nodeB have distinct IPv4
	endA2 := &config.LinkEnd{
		Name:      "node-a",
		Interface: "wg42node-b1",
	}
	endB2 := &config.LinkEnd{
		Name:      "node-b",
		Interface: "wg42node-a1",
	}
	confLink2, err := GenerateWgConfigContent(nodeA, nodeB, endA2, endB2, nil, true)
	if err != nil {
		t.Fatalf("GenerateWgConfigContent link 2 failed: %v", err)
	}
	expectedLocalLink2, _, _ := DeriveIPv4LinkLocal(nodeA.IP, nodeB.IP, 1)
	if !strings.Contains(confLink2, expectedLocalLink2) {
		t.Errorf("Expected '%s' for second link, got:\n%s", expectedLocalLink2, confLink2)
	}
	if expectedLocal == expectedLocalLink2 {
		t.Errorf("Expected distinct IPv4 addresses for link 0 (%s) and link 1 (%s)", expectedLocal, expectedLocalLink2)
	}
	if expectedLocal == expectedRemote {
		t.Errorf("Expected distinct local (%s) and remote (%s) IPv4 addresses", expectedLocal, expectedRemote)
	}
}

func TestBirdConfigWithAssignIPv4_UsesIPv6Exclusively(t *testing.T) {
	nodeA := &config.Node{
		Name: "node-a",
		IP:   "192.168.100.1",
		ASN:  4224420001,
	}
	nodeB := &config.Node{
		Name: "node-b",
		IP:   "192.168.100.2",
		ASN:  4224420002,
	}
	expectedA6, _ := DeriveIPv6LinkLocalAddressOnly(nodeA.IP)
	expectedB6, _ := DeriveIPv6LinkLocalAddressOnly(nodeB.IP)

	link := config.Link{
		AssignIPv4: true,
		From: config.LinkEnd{
			Name:      "node-a",
			Interface: "wg42node-b",
			Address:   expectedA6 + "/64",
		},
		To: config.LinkEnd{
			Name:      "node-b",
			Interface: "wg42node-a",
			Address:   expectedB6 + "/64",
		},
	}

	conf, err := GenerateBirdConfig(nodeA, []config.Node{*nodeA, *nodeB}, []config.Link{link})
	if err != nil {
		t.Fatalf("GenerateBirdConfig failed: %v", err)
	}

	// Verify BIRD BGP peering uses IPv6 link-local neighbor exclusively
	expectedNeighbor := fmt.Sprintf("neighbor %s %% 'wg42node-b' as 4224420002", expectedB6)
	if !strings.Contains(conf, expectedNeighbor) {
		t.Errorf("Expected BIRD neighbor to use IPv6 link-local '%s', got:\n%s", expectedNeighbor, conf)
	}
	if strings.Contains(conf, "neighbor 169.254.") {
		t.Errorf("BIRD peering should never use 169.254.X.X, got:\n%s", conf)
	}
}

func TestResolvePeerEndpointWithTag(t *testing.T) {
	nodeA := &config.Node{
		Name: "node-a",
		IP:   "172.20.1.10",
		Entrypoints: []config.Entrypoint{
			{IP: "1.1.1.1", Tags: []string{"cn2"}},
			{IP: "1.1.1.2", Tags: []string{"cmi"}},
		},
	}
	nodeB := &config.Node{
		Name: "node-b",
		IP:   "172.20.1.11",
		Entrypoints: []config.Entrypoint{
			{IP: "2.2.2.1", Tags: []string{"cn2"}},
			{IP: "2.2.2.2", Tags: []string{"cmi"}},
			{IP: "2.2.2.3", Tags: []string{"cmi"}},
			{IP: "", Tags: []string{"nat"}},
		},
	}

	// Default built-in tag matching picks cn2 (first matching tag between nodeA and nodeB)
	epDefault, _, _ := ResolvePeerEndpointWithTag(nodeA, nodeB, "", nil, 51820)
	if epDefault != "2.2.2.1:51820" {
		t.Fatalf("expected default match 2.2.2.1:51820, got %s", epDefault)
	}

	// Pinned tag "CMI" (case-insensitive) picks the FIRST entrypoint with tag "cmi" (2.2.2.2), bypassing built-in matching
	epPinned, _, selectedEP := ResolvePeerEndpointWithTag(nodeA, nodeB, "CMI", nil, 51821)
	if epPinned != "2.2.2.2:51821" {
		t.Fatalf("expected pinned tag endpoint 2.2.2.2:51821, got %s", epPinned)
	}
	if selectedEP == nil || selectedEP.IP != "2.2.2.2" {
		t.Fatalf("expected selectedEP 2.2.2.2, got %+v", selectedEP)
	}

	// Pinned tag matching a "none" entrypoint returns empty string (no fallback)
	epNat, _, _ := ResolvePeerEndpointWithTag(nodeA, nodeB, "nat", nil, 51822)
	if epNat != "" {
		t.Fatalf("expected empty endpoint for none entrypoint tag, got %s", epNat)
	}

	// Pinned tag with no matching entrypoint returns empty string (does NOT fall back to built-in matching)
	epMissing, _, _ := ResolvePeerEndpointWithTag(nodeA, nodeB, "nonexistent", nil, 51823)
	if epMissing != "" {
		t.Fatalf("expected empty endpoint for unmatched pinned tag, got %s", epMissing)
	}

	// ResolveUnderlyingLinkEndpoint honors peerEnd.Tag when selfEnd.Endpoint is empty
	fromEnd := &config.LinkEnd{Name: "node-a", ListenPort: 51820}
	toEnd := &config.LinkEnd{Name: "node-b", ListenPort: 51821, Tag: "cmi"}
	if got := ResolveUnderlyingLinkEndpoint(nodeA, nodeB, fromEnd, toEnd); got != "2.2.2.2:51821" {
		t.Fatalf("expected ResolveUnderlyingLinkEndpoint to use toEnd.Tag -> 2.2.2.2:51821, got %s", got)
	}
}

