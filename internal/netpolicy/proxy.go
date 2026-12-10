package netpolicy

import (
	"net"
	"strings"
)

// TrustedProxy reports whether ip belongs to one of the configured proxy
// networks. A nil IP or an empty list is never trusted.
func TrustedProxy(ip net.IP, networks []*net.IPNet) bool {
	if ip == nil {
		return false
	}
	for _, network := range networks {
		if network != nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

// ClientIP resolves the client address for a request received from remote.
// Forwarding headers are used only when the direct peer is trusted. The
// X-Forwarded-For list is walked from the right, because each proxy appends the
// address it received the request from; the first address that is not itself a
// trusted proxy is the client. Anything further left was supplied by the
// client and is ignored. X-Real-IP is a fallback when X-Forwarded-For is empty
// or malformed. ok is false when no forwarding header was accepted.
func ClientIP(remote string, forwarded []string, realIP string, trusted func(net.IP) bool) (net.IP, bool) {
	if trusted == nil {
		trusted = func(net.IP) bool { return false }
	}
	peer := remoteIP(remote)
	if peer == nil || !trusted(peer) {
		return peer, false
	}

	var hops []string
	for _, header := range forwarded {
		hops = append(hops, strings.Split(header, ",")...)
	}
	var client net.IP
	for i := len(hops) - 1; i >= 0; i-- {
		candidate := net.ParseIP(strings.TrimSpace(hops[i]))
		if candidate == nil {
			break
		}
		client = candidate
		if !trusted(candidate) {
			break
		}
	}
	if client == nil {
		if candidate := net.ParseIP(strings.TrimSpace(realIP)); candidate != nil {
			client = candidate
		}
	}
	if client == nil {
		return peer, false
	}
	return client, true
}

func remoteIP(remote string) net.IP {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remote))
	if err != nil {
		host = strings.TrimSpace(remote)
	}
	host = strings.Trim(host, "[]")
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	return net.ParseIP(host)
}
