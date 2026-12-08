// Package netpolicy holds the shared plaintext-host rule for bearer-key
// traffic. HTTPS is always acceptable. For an endpoint host, plaintext is only
// acceptable on localhost or a literal loopback, private or CGNAT address.
// Hostnames and public addresses need an explicit opt-in; link-local endpoint
// hosts do too. For a TCP peer, link-local addresses are local and accepted.
package netpolicy

import (
	"net"
	"strings"
)

var sharedAddressSpace = &net.IPNet{IP: net.IPv4(100, 64, 0, 0).To4(), Mask: net.CIDRMask(10, 32)}

// PlaintextHostAllowed reports whether an http endpoint may use host without
// an explicit opt-in.
func PlaintextHostAllowed(host string) bool {
	host = strings.TrimSpace(host)
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || sharedAddressSpace.Contains(ip)
}

// EnvAllowPlaintext explicitly allows plaintext HTTP for clients outside the
// local ranges.
const EnvAllowPlaintext = "DIY_ORCH_ALLOW_PLAINTEXT"

// PlaintextClientAllowed reports whether a TCP peer may talk plaintext HTTP
// without an explicit opt-in: loopback, private, link-local or CGNAT.
func PlaintextClientAllowed(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return true
	}
	return sharedAddressSpace.Contains(ip)
}

// PlaintextRemoteAllowed is PlaintextClientAllowed for a host:port remote
// address, as found in net.Conn.RemoteAddr or http.Request.RemoteAddr.
func PlaintextRemoteAllowed(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	host = strings.Trim(host, "[]")
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	return PlaintextClientAllowed(net.ParseIP(host))
}

// EnvTrue reports whether the named environment value is a yes.
func EnvTrue(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
