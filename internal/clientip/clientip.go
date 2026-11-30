// Package clientip resolves the originating client IP from an HTTP request
// while only trusting forwarded headers when the immediate peer is on a
// configured trusted-proxy list.
//
// Without this, anyone able to reach the binary directly can spoof the
// X-Forwarded-For header and bypass the IP blacklist, evade
// the comment rate-limit, or impersonate another reader's like/stamp
// fingerprint. Operators behind a known proxy (Cloudflare, nginx,
// Caddy) opt in via SB_TRUSTED_PROXIES; everyone else gets RemoteAddr.
package clientip

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Resolver decides whether forwarded headers may be trusted. The zero
// value trusts nothing — handlers always see the immediate peer's IP.
type Resolver struct {
	trusted []netip.Prefix
}

// Parse reads a comma-separated CIDR / single-address list and returns a
// Resolver. Empty input yields the zero Resolver. A bare address ("10.0.0.1")
// is accepted as a /32 (IPv4) or /128 (IPv6) for convenience.
func Parse(spec string) (Resolver, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return Resolver{}, nil
	}
	var prefixes []netip.Prefix
	for _, raw := range strings.Split(spec, ",") {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		p, err := parseEntry(entry)
		if err != nil {
			return Resolver{}, fmt.Errorf("clientip: %q: %w", entry, err)
		}
		prefixes = append(prefixes, p)
	}
	return Resolver{trusted: prefixes}, nil
}

func parseEntry(entry string) (netip.Prefix, error) {
	if strings.Contains(entry, "/") {
		return netip.ParsePrefix(entry)
	}
	addr, err := netip.ParseAddr(entry)
	if err != nil {
		return netip.Prefix{}, err
	}
	bits := 32
	if addr.Is6() {
		bits = 128
	}
	return netip.PrefixFrom(addr, bits), nil
}

// From returns the client IP for the request. Forwarded headers are
// consulted only when the immediate peer (r.RemoteAddr) is trusted; the
// result is then the rightmost X-Forwarded-For entry that is not itself
// a trusted proxy. The peer's own address is returned when the header is
// absent, when every entry is trusted, or when an entry examined before
// reaching an untrusted one is not a valid IP. Result is always portless
// and may be empty if the request carried no usable address.
//
// The header is read right to left because proxies such as nginx's
// $proxy_add_x_forwarded_for append to whatever the client sent: only
// the entries added by trusted proxies are reliable, and the leftmost
// one is whatever the client chose to write. X-Real-IP is deliberately
// ignored — nothing in the request says whether a proxy set it or passed
// the client's value through.
func (r Resolver) From(req *http.Request) string {
	peer := remoteHost(req.RemoteAddr)
	if !r.trusts(peer) {
		return peer
	}
	hops := forwardedHops(req.Header.Values("X-Forwarded-For"))
	for i := len(hops) - 1; i >= 0; i-- {
		addr, err := netip.ParseAddr(hops[i])
		if err != nil {
			return peer
		}
		addr = addr.Unmap().WithZone("")
		if !r.trustsAddr(addr) {
			return addr.String()
		}
	}
	return peer
}

// forwardedHops flattens every X-Forwarded-For line into one ordered list;
// RFC 9110 lets a proxy add a second header line instead of appending to
// the first, and the combined value is the lines joined in order.
func forwardedHops(lines []string) []string {
	var hops []string
	for _, line := range lines {
		for _, hop := range strings.Split(line, ",") {
			hops = append(hops, strings.TrimSpace(hop))
		}
	}
	return hops
}

func (r Resolver) trusts(host string) bool {
	if len(r.trusted) == 0 || host == "" {
		return false
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return r.trustsAddr(addr.Unmap().WithZone(""))
}

// trustsAddr expects an unmapped address and also tries its IPv4-mapped
// form, so a proxy listed as "::ffff:127.0.0.1" or "::ffff:0:0/96" keeps
// matching after callers unmap the peer and the forwarded hops.
func (r Resolver) trustsAddr(addr netip.Addr) bool {
	mapped := netip.AddrFrom16(addr.As16())
	for _, p := range r.trusted {
		if p.Contains(addr) || p.Contains(mapped) {
			return true
		}
	}
	return false
}

// remoteHost strips the port from an http.Request.RemoteAddr value
// ("1.2.3.4:5678" -> "1.2.3.4", "[::1]:80" -> "::1"). RemoteAddr is
// not guaranteed to carry a port (CGI mode, tests), so a missing port
// is not an error — return the input as-is in that case.
func remoteHost(addr string) string {
	if addr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}
