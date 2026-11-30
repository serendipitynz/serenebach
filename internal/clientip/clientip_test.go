package clientip

import (
	"net/http/httptest"
	"testing"
)

func TestZeroResolverIgnoresForwardedHeaders(t *testing.T) {
	// Default deployment: no proxy list configured. Even when the client
	// sends X-Forwarded-For, the handler must see RemoteAddr.
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.5:54321"
	r.Header.Set("X-Forwarded-For", "198.51.100.9")

	if got := (Resolver{}).From(r); got != "203.0.113.5" {
		t.Errorf("From = %q, want 203.0.113.5 (forwarded header must be ignored)", got)
	}
}

func TestTrustedPeerResolvesXForwardedForFromTheRight(t *testing.T) {
	resolver, err := Parse("10.0.0.0/8, 172.16.0.0/12")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cases := []struct {
		name  string
		lines []string
		want  string
	}{
		// nginx's $proxy_add_x_forwarded_for appends the peer it saw to
		// whatever the client sent, so the leftmost value is the client's
		// own choice and must not win.
		{"appended to client value", []string{"198.51.100.99, 203.0.113.7"}, "203.0.113.7"},
		{"single entry", []string{"203.0.113.7"}, "203.0.113.7"},
		{"skips trusted hops", []string{"198.51.100.99, 203.0.113.7, 10.0.0.5, 172.18.0.3"}, "203.0.113.7"},
		{"multiple header lines read in order", []string{"198.51.100.99", "203.0.113.7, 10.0.0.5"}, "203.0.113.7"},
		{"invalid value left of the client is never reached", []string{"<script>, 203.0.113.7"}, "203.0.113.7"},
		{"all hops trusted", []string{"10.0.0.9, 10.0.0.5"}, "172.18.0.2"},
		{"no header", nil, "172.18.0.2"},
		{"IPv4-mapped address is unmapped", []string{"::ffff:203.0.113.7"}, "203.0.113.7"},
		{"IPv4-mapped trusted hop is skipped", []string{"203.0.113.7, ::ffff:10.0.0.5"}, "203.0.113.7"},
		{"zone is dropped", []string{"fe80::1%eth0"}, "fe80::1"},
		{"IPv6 client", []string{"2001:db8::7, 10.0.0.5"}, "2001:db8::7"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = "172.18.0.2:443"
			for _, line := range tc.lines {
				r.Header.Add("X-Forwarded-For", line)
			}
			if got := resolver.From(r); got != tc.want {
				t.Errorf("From = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTrustedPeerFallsBackToPeerOnInvalidForwardedValue(t *testing.T) {
	resolver, _ := Parse("10.0.0.0/8")
	cases := []struct {
		name string
		xff  string
	}{
		{"not an address", "not-an-ip"},
		{"address with port", "203.0.113.7:1234"},
		{"bracketed IPv6", "[2001:db8::7]"},
		{"empty value", ""},
		{"trailing comma", "203.0.113.7,"},
		{"empty element", "203.0.113.7, , 10.0.0.5"},
		{"invalid behind a trusted hop", "203.0.113.7, bogus, 10.0.0.5"},
		{"markup", "<b>203.0.113.7</b>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = "10.1.2.3:443"
			r.Header.Set("X-Forwarded-For", tc.xff)
			if got := resolver.From(r); got != "10.1.2.3" {
				t.Errorf("From = %q, want peer 10.1.2.3", got)
			}
		})
	}
}

func TestTrustedPeerIgnoresXRealIP(t *testing.T) {
	// A proxy that does not set X-Real-IP passes the client's value
	// through, and the request does not say which happened.
	resolver, _ := Parse("127.0.0.1")
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:8080"
	r.Header.Set("X-Real-IP", "198.51.100.42")

	if got := resolver.From(r); got != "127.0.0.1" {
		t.Errorf("From = %q, want peer 127.0.0.1 (X-Real-IP must be ignored)", got)
	}
}

func TestIPv4MappedTrustedProxyEntries(t *testing.T) {
	cases := []struct {
		name   string
		spec   string
		remote string
		xff    string
		want   string
	}{
		{"mapped entry, mapped peer", "::ffff:127.0.0.1", "[::ffff:127.0.0.1]:8080", "203.0.113.7", "203.0.113.7"},
		{"mapped entry, IPv4 peer", "::ffff:127.0.0.1", "127.0.0.1:8080", "203.0.113.7", "203.0.113.7"},
		{"mapped CIDR, IPv4 peer", "::ffff:10.0.0.0/104", "10.1.2.3:8080", "203.0.113.7", "203.0.113.7"},
		{"mapped CIDR skips IPv4 hop", "::ffff:10.0.0.0/104", "10.1.2.3:8080", "203.0.113.7, 10.0.0.5", "203.0.113.7"},
		{"mapped range covers every IPv4 hop", "::ffff:0:0/96", "10.1.2.3:8080", "203.0.113.7, 10.0.0.5", "10.1.2.3"},
		{"mapped entry skips mapped hop", "::ffff:127.0.0.1, ::ffff:10.0.0.5", "127.0.0.1:8080", "203.0.113.7, ::ffff:10.0.0.5", "203.0.113.7"},
		{"mapped entry does not trust other peers", "::ffff:127.0.0.1", "127.0.0.2:8080", "203.0.113.7", "127.0.0.2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resolver, err := Parse(tc.spec)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tc.remote
			r.Header.Set("X-Forwarded-For", tc.xff)
			if got := resolver.From(r); got != tc.want {
				t.Errorf("From = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTrustedIPv4MappedPeer(t *testing.T) {
	resolver, _ := Parse("127.0.0.1")
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "[::ffff:127.0.0.1]:8080"
	r.Header.Set("X-Forwarded-For", "203.0.113.7")

	if got := resolver.From(r); got != "203.0.113.7" {
		t.Errorf("From = %q, want 203.0.113.7 (mapped loopback peer is trusted)", got)
	}
}

func TestUntrustedPeerDoesNotPromoteForgedHeader(t *testing.T) {
	// The proxy list trusts the loopback only, so a direct attacker on
	// the public internet cannot use XFF to forge a "trusted" address.
	resolver, _ := Parse("127.0.0.1/32")
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.5:54321"
	r.Header.Set("X-Forwarded-For", "10.0.0.1") // attacker-controlled
	r.Header.Set("X-Real-IP", "10.0.0.1")

	if got := resolver.From(r); got != "203.0.113.5" {
		t.Errorf("From = %q, want 203.0.113.5 (untrusted peer must ignore forwarded headers)", got)
	}
}

func TestParseAcceptsBareAddressesAndCIDRMix(t *testing.T) {
	// Mix of bare v4, v4 CIDR, and bare v6 — bare addresses become
	// /32 or /128 so operators don't have to remember the suffix.
	resolver, err := Parse(" 127.0.0.1, 10.0.0.0/8 , ::1 ")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cases := []struct {
		remote string
		trust  bool
	}{
		{"127.0.0.1:1", true},
		{"10.5.5.5:1", true},
		{"[::1]:1", true},
		{"203.0.113.5:1", false},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = tc.remote
		req.Header.Set("X-Forwarded-For", "198.51.100.9")
		got := resolver.From(req)
		// When trusted, the forwarded header takes over; when not, the
		// peer's own host wins. Use that to assert trust state.
		if tc.trust && got != "198.51.100.9" {
			t.Errorf("RemoteAddr=%s: expected to trust peer, got %q", tc.remote, got)
		}
		if !tc.trust && got == "198.51.100.9" {
			t.Errorf("RemoteAddr=%s: expected NOT to trust peer", tc.remote)
		}
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	if _, err := Parse("not-an-ip"); err == nil {
		t.Errorf("Parse: want error for garbage input")
	}
	if _, err := Parse("10.0.0.0/99"); err == nil {
		t.Errorf("Parse: want error for invalid CIDR")
	}
}

func TestParseEmptyIsZeroResolver(t *testing.T) {
	r, err := Parse("")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(r.trusted) != 0 {
		t.Errorf("empty input must yield zero Resolver, got %d entries", len(r.trusted))
	}
}
