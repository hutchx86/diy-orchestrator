package oidcauth

import (
	"context"
	"testing"
)

func TestNewValidatesBeforeDiscovery(t *testing.T) {
	cases := []Config{
		{},
		{IssuerURL: "https://id.example", ClientID: "c", ClientSecret: "s"},
		{IssuerURL: "https://id.example", ClientID: "c", ClientSecret: "s", RedirectURL: "https://x/cb"},
	}
	for i, cfg := range cases {
		if _, err := New(context.Background(), cfg); err == nil {
			t.Errorf("case %d: expected an error", i)
		}
	}
}
