// Package netpolicy holds the shared plaintext-host rule for bearer-key
// traffic. HTTPS is always acceptable; plaintext is only acceptable on
// localhost or a literal loopback, private or CGNAT address. Hostnames,
// link-local and public addresses need an explicit opt-in.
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
