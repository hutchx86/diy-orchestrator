package netpolicy

import (
	"net"
	"testing"
)

func mustCIDR(t *testing.T, raw string) *net.IPNet {
	t.Helper()
	_, network, err := net.ParseCIDR(raw)
	if err != nil {
		t.Fatal(err)
	}
	return network
}

func TestTrustedProxy(t *testing.T) {
	networks := []*net.IPNet{mustCIDR(t, "127.0.0.1/32"), mustCIDR(t, "10.0.0.0/8")} // leak-allow: test address
	for _, tc := range []struct {
		ip   string
		want bool
	}{
		{"127.0.0.1", true},
		{"10.1.2.3", true},     // leak-allow: test address
		{"192.168.1.1", false}, // leak-allow: test address
		{"", false},
	} {
		if got := TrustedProxy(net.ParseIP(tc.ip), networks); got != tc.want {
			t.Errorf("TrustedProxy(%q) = %v, want %v", tc.ip, got, tc.want)
		}
	}
	if TrustedProxy(net.ParseIP("127.0.0.1"), nil) {
		t.Error("nil network list trusted loopback")
	}
}

func TestClientIP(t *testing.T) {
	trusted := func(ip net.IP) bool {
		return TrustedProxy(ip, []*net.IPNet{mustCIDR(t, "10.0.0.0/8"), mustCIDR(t, "fd00::/8")}) // leak-allow: test address
	}
	for _, tc := range []struct {
		name      string
		remote    string
		forwarded []string
		realIP    string
		want      string
		wantOK    bool
	}{
		{"untrusted peer ignores XFF", "203.0.113.9:4000", []string{"10.0.0.1, 198.51.100.7"}, "", "203.0.113.9", false},             // leak-allow: test address
		{"trusted peer takes rightmost untrusted hop", "10.0.0.1:4000", []string{"203.0.113.9, 10.0.0.2"}, "", "203.0.113.9", true},  // leak-allow: test address
		{"client-supplied left hop ignored", "10.0.0.1:4000", []string{"8.8.8.8, 198.51.100.7, 10.0.0.2"}, "", "198.51.100.7", true}, // leak-allow: test address
		{"all hops trusted returns leftmost", "10.0.0.1:4000", []string{"10.0.0.5, 10.0.0.2"}, "", "10.0.0.5", true},                 // leak-allow: test address
		{"multiple headers", "10.0.0.1:4000", []string{"203.0.113.9", "10.0.0.2"}, "", "203.0.113.9", true},                          // leak-allow: test address
		{"X-Real-IP fallback", "10.0.0.1:4000", nil, "198.51.100.7", "198.51.100.7", true},                                           // leak-allow: test address
		{"invalid header falls back to peer", "10.0.0.1:4000", []string{"not-an-ip"}, "", "10.0.0.1", false},                         // leak-allow: test address
		{"IPv6 trusted peer", "[fd00::1]:4000", []string{"2001:db8::7, fd00::2"}, "", "2001:db8::7", true},                           // leak-allow: test address
	} {
		got, ok := ClientIP(tc.remote, tc.forwarded, tc.realIP, trusted)
		if got == nil || got.String() != tc.want || ok != tc.wantOK {
			t.Errorf("%s: ClientIP = %v, %v; want %s, %v", tc.name, got, ok, tc.want, tc.wantOK)
		}
	}
}
