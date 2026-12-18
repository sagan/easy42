package compiler

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"hash/fnv"
	"net"
	"strconv"
	"strings"
)

// DeriveIPv6LinkLocal converts an IPv4 address like "192.168.100.10" to "fe80::c0a8:640a/64".
// When an optional linkIndex > 0 is provided (for multiple links between the same node pair),
// linkIndex is encoded into the upper 32 bits of the 64-bit interface identifier
// (e.g. "fe80::1:c0a8:640a/64") so it never collides with another node's IPv4-derived address.
func DeriveIPv6LinkLocal(ipv4Str string, linkIndex ...int) (string, error) {
	ip := net.ParseIP(strings.TrimSpace(ipv4Str))
	if ip == nil {
		return "", fmt.Errorf("invalid IPv4 address: %s", ipv4Str)
	}

	ipv4 := ip.To4()
	if ipv4 == nil {
		return "", fmt.Errorf("not an IPv4 address: %s", ipv4Str)
	}

	// Format as fe80::%x:%x/64 (or fe80::<idx>:%x:%x/64 when linkIndex > 0)
	part1 := uint16(ipv4[0])<<8 | uint16(ipv4[1])
	part2 := uint16(ipv4[2])<<8 | uint16(ipv4[3])

	if len(linkIndex) > 0 && linkIndex[0] > 0 {
		idx := uint32(linkIndex[0])
		hi := uint16(idx >> 16)
		lo := uint16(idx & 0xffff)
		if hi > 0 {
			return fmt.Sprintf("fe80::%x:%x:%x:%x/64", hi, lo, part1, part2), nil
		}
		return fmt.Sprintf("fe80::%x:%x:%x/64", lo, part1, part2), nil
	}

	return fmt.Sprintf("fe80::%x:%x/64", part1, part2), nil
}

// DeriveIPv6LinkLocalAddressOnly returns the IPv6 link-local address without prefix
func DeriveIPv6LinkLocalAddressOnly(ipv4Str string, linkIndex ...int) (string, error) {
	cidr, err := DeriveIPv6LinkLocal(ipv4Str, linkIndex...)
	if err != nil {
		return "", err
	}
	parts := strings.Split(cidr, "/")
	return parts[0], nil
}

// compareIPs orders two IPs deterministically (by IP byte values if parseable, or lexicographically).
func compareIPs(ip1, ip2 string) int {
	p1 := net.ParseIP(ip1)
	p2 := net.ParseIP(ip2)
	if p1 != nil && p2 != nil {
		p1v4 := p1.To4()
		p2v4 := p2.To4()
		if p1v4 != nil && p2v4 != nil {
			if c := bytes.Compare(p1v4, p2v4); c != 0 {
				return c
			}
		} else if p1v4 == nil && p2v4 == nil {
			if c := bytes.Compare(p1.To16(), p2.To16()); c != 0 {
				return c
			}
		}
	}
	return strings.Compare(ip1, ip2)
}

// DeriveIPv4LinkLocal derives a deterministic pair of 169.254.X.X/32 link-local addresses
// from both nodes' main IPs and an optional link index.
// The derivation is deterministic: the two nodes' main IPs are sorted, and the hash material
// is the sorted two nodes' main IP and link index (e.g. "<ipLow>-<ipHigh>#<linkIndex>").
// The node corresponding to node1IP receives the first address in the returned pair,
// and the node corresponding to node2IP receives the second address.
// The returned addresses form a consecutive /30 pair (4*k + 1 and 4*k + 2) safely within RFC 3927.
func DeriveIPv4LinkLocal(node1IP, node2IP string, linkIndex ...int) (string, string, error) {
	clean1 := strings.TrimSpace(node1IP)
	if idx := strings.Index(clean1, "/"); idx != -1 {
		clean1 = clean1[:idx]
	}
	clean2 := strings.TrimSpace(node2IP)
	if idx := strings.Index(clean2, "/"); idx != -1 {
		clean2 = clean2[:idx]
	}
	if clean1 == "" || clean2 == "" {
		return "", "", fmt.Errorf("empty IP address")
	}

	cmp := compareIPs(clean1, clean2)
	var sorted1, sorted2 string
	isFirstLow := true
	if cmp <= 0 {
		sorted1, sorted2 = clean1, clean2
		isFirstLow = true
	} else {
		sorted1, sorted2 = clean2, clean1
		isFirstLow = false
	}

	idx := 0
	if len(linkIndex) > 0 && linkIndex[0] > 0 {
		idx = linkIndex[0]
	}

	h := fnv.New32a()
	fmt.Fprintf(h, "%s-%s#%d", sorted1, sorted2, idx)
	sum := h.Sum32()

	// RFC 3927 allocates 169.254.0.0/16, reserving 169.254.0.x and 169.254.255.x.
	// Host addresses range from 169.254.1.1 to 169.254.254.254.
	// We allocate a /30 subnet pair (4*k + 1 and 4*k + 2) in 169.254.x1.0/24.
	x1 := 1 + int((sum>>8)%254)
	base := int(sum%64) * 4
	host1 := base + 1
	host2 := base + 2

	addrLow := fmt.Sprintf("169.254.%d.%d/32", x1, host1)
	addrHigh := fmt.Sprintf("169.254.%d.%d/32", x1, host2)

	if isFirstLow {
		return addrLow, addrHigh, nil
	}
	return addrHigh, addrLow, nil
}

// DeriveIPv4LinkLocalPair is an alias for DeriveIPv4LinkLocal returning the pair of addresses.
func DeriveIPv4LinkLocalPair(node1IP, node2IP string, linkIndex ...int) (string, string, error) {
	return DeriveIPv4LinkLocal(node1IP, node2IP, linkIndex...)
}

// DeriveIPv4LinkLocalAddressOnly returns the pair of IPv4 link-local addresses without CIDR prefix.
func DeriveIPv4LinkLocalAddressOnly(node1IP, node2IP string, linkIndex ...int) (string, string, error) {
	c1, c2, err := DeriveIPv4LinkLocal(node1IP, node2IP, linkIndex...)
	if err != nil {
		return "", "", err
	}
	strip := func(cidr string) string {
		parts := strings.Split(cidr, "/")
		return parts[0]
	}
	return strip(c1), strip(c2), nil
}

// DeriveIPv4LinkLocalAddressOnlyPair is an alias for DeriveIPv4LinkLocalAddressOnly.
func DeriveIPv4LinkLocalAddressOnlyPair(node1IP, node2IP string, linkIndex ...int) (string, string, error) {
	return DeriveIPv4LinkLocalAddressOnly(node1IP, node2IP, linkIndex...)
}

// DeriveNodeIPv4LinkLocal derives the 169.254.X.X/32 link-local address for selfIP in the link with peerIP.
func DeriveNodeIPv4LinkLocal(selfIP, peerIP string, linkIndex ...int) (string, error) {
	selfAddr, _, err := DeriveIPv4LinkLocal(selfIP, peerIP, linkIndex...)
	return selfAddr, err
}

// DerivePortFromIP derives a default WireGuard listen port based on peer IP:
// 20000 + hash(other_end_peer_ip) % 10000 (range 20000-29999).
// It uses FNV-1a 32-bit hash for an even, random, and deterministic distribution.
func DerivePortFromIP(ip string) int {
	clean := strings.TrimSpace(ip)
	if clean == "" {
		return 20000
	}
	h := fnv.New32a()
	h.Write([]byte(clean))
	return 20000 + int(h.Sum32()%10000)
}

// DerivePortFromASN extracts the last 5 digits of an ASN (e.g. 4224420001 -> 20001).
// Deprecated: use DerivePortFromIP instead.
func DerivePortFromASN(asn uint64) int {
	last5 := int(asn % 100000)
	if last5 >= 1024 && last5 <= 65535 {
		return last5
	}
	// Fallback in 20000-29999 range
	return 20000 + int(asn%10000)
}

// StripHostPort strips user@, brackets, and :port from a host/server address if present.
func StripHostPort(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.LastIndex(s, "@"); idx != -1 {
		s = s[idx+1:]
	}
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		return s[1 : len(s)-1]
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		return h
	}
	return s
}

// FormatHostPort formats an IP (v4 or v6) or domain with a port
func FormatHostPort(host string, port int) string {
	host = StripHostPort(host)
	// Check if IPv6
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return fmt.Sprintf("[%s]:%d", host, port)
	}
	return fmt.Sprintf("%s:%d", host, port)
}

// ParsePortRange parses a range string like "2000-2999" into start and end
func ParsePortRange(rangeStr string) (int, int, error) {
	parts := strings.Split(strings.TrimSpace(rangeStr), "-")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid port range: %s", rangeStr)
	}
	start, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, err
	}
	end, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, err
	}
	return start, end, nil
}

// DeriveClientIPv6ULA derives a deterministic ULA IPv6 address (fd42:c11e:<h1:x>:<h2:x>::2/128)
// for a client node connected to its parent internal node, so IPv6 traffic can be forwarded.
func DeriveClientIPv6ULA(parentName, clientName string) string {
	h := fnv.New32a()
	fmt.Fprintf(h, "%s/%s", strings.TrimSpace(parentName), strings.TrimSpace(clientName))
	sum := h.Sum32()
	p1 := uint16(sum >> 16)
	p2 := uint16(sum & 0xffff)
	return fmt.Sprintf("fd42:c11e:%x:%x::2/128", p1, p2)
}

// GenerateRandomClientIPv6ULA127 generates a random RFC 4193 ULA /127 point-to-point IPv6 pair
// (e.g. fdXX:...::0/127 and fdXX:...::1/127) for a client node link's two endpoints.
func GenerateRandomClientIPv6ULA127() (string, string, error) {
	var b [16]byte
	if _, err := rand.Read(b[1:]); err != nil {
		return "", "", fmt.Errorf("failed to generate random IPv6 ULA: %w", err)
	}
	b[0] = 0xfd // RFC 4193 ULA prefix fd00::/8
	b[15] &= 0xfe
	addr1 := net.IP(append([]byte(nil), b[:]...)).String() + "/127"
	b[15] |= 0x01
	addr2 := net.IP(append([]byte(nil), b[:]...)).String() + "/127"
	return addr1, addr2, nil
}
