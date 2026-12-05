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
