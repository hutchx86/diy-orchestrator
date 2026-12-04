package main

import (
	"net"
	"testing"
)

func TestLocalIP(t *testing.T) {
	cases := []struct {
		name string
		ip   net.IP
		want bool
	}{
		{"loopback4", net.IPv4(127, 0, 0, 1), true},
		{"loopback6", net.IP{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}, true},
		{"rfc1918a", net.IPv4(10, 10, 10, 155), true},
		{"rfc1918b", net.IPv4(172, 16, 4, 2), true},
		{"rfc1918c", net.IPv4(192, 168, 1, 10), true},
		{"cgnat", net.IPv4(100, 64, 0, 1), true},
		{"ula", net.IP{0xfd, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}, true},
		{"linklocal6", net.IP{0xfe, 0x80, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}, true},
		{"public4", net.IPv4(198, 51, 100, 9), false},
	}
	for _, tc := range cases {
		if got := localIP(tc.ip); got != tc.want {
			t.Errorf("localIP(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
