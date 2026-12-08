package main

import (
	"testing"
	"time"
)

func TestParseInterval(t *testing.T) {
	for _, tc := range []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"30s", 30 * time.Second, false},
		{"2m", 2 * time.Minute, false},
		{"15", 15 * time.Second, false},
		{"0.5", 500 * time.Millisecond, false},
		{"0", 0, true},
		{"-5s", 0, true},
		{"-1", 0, true},
		{"soon", 0, true},
		{"", 0, true},
	} {
		got, err := parseInterval(tc.in)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("parseInterval(%q) = %v, %v; want %v, err %v", tc.in, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestDetectAddressUsesRouteToEndpoint(t *testing.T) {
	// A UDP connect sends nothing; it only selects the source address.
	if got := detectAddress("http://127.0.0.1:8099"); got != "127.0.0.1" {
		t.Fatalf("detectAddress(loopback endpoint) = %q, want 127.0.0.1", got)
	}
}
