package netpolicy

import "testing"

func TestPlaintextHostAllowed(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost":     true,
		"127.0.0.1":     true,
		"127.0.0.2":     true,
		"::1":           true,
		"10.0.0.5":      true, // leak-allow: test address
		"172.16.4.2":    true, // leak-allow: test address
		"192.168.1.20":  true, // leak-allow: test address
		"100.64.0.1":    true, // leak-allow: test address
		"100.127.255.1": true, // leak-allow: test address
		"fd00::1":       true, // leak-allow: test address
		"8.8.8.8":       false,
		"192.0.2.10":    false,
		"169.254.10.5":  false, // leak-allow: test address
		"100.128.0.1":   false, // leak-allow: test address
		"orch.example":  false,
		"orch.lan":      false, // leak-allow: test address
		"":              false,
	} {
		if got := PlaintextHostAllowed(host); got != want {
			t.Errorf("PlaintextHostAllowed(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestPlaintextRemoteAllowed(t *testing.T) {
	for remote, want := range map[string]bool{
		"127.0.0.1:5000":   true,
		"[::1]:5000":       true,
		"10.1.2.3:80":      true, // leak-allow: test address
		"192.168.0.9:1":    true, // leak-allow: test address
		"100.64.1.1:1":     true, // leak-allow: test address
		"169.254.1.1:1":    true, // leak-allow: test address
		"[fe80::1%eth0]:1": true, // leak-allow: test address
		"[fd12::5]:443":    true, // leak-allow: test address
		"8.8.8.8:53":       false,
		"[2001:db8::1]:1":  false,
		"203.0.113.7:9":    false,
		"not-an-address":   false,
		"":                 false,
	} {
		if got := PlaintextRemoteAllowed(remote); got != want {
			t.Errorf("PlaintextRemoteAllowed(%q) = %v, want %v", remote, got, want)
		}
	}
}

func TestEnvTrue(t *testing.T) {
	for value, want := range map[string]bool{"1": true, "TRUE": true, " yes ": true, "on": true,
		"": false, "0": false, "no": false, "off": false} {
		if got := EnvTrue(value); got != want {
			t.Errorf("EnvTrue(%q) = %v, want %v", value, got, want)
		}
	}
}
