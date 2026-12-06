package uiview

import (
	"testing"

	"github.com/hutchx86/diy-orchestrator/internal/info"
)

func TestMetricKeepsFractionalCounts(t *testing.T) {
	cases := []struct {
		value float64
		want  string
	}{
		{0.2, "0.20"},
		{0.25, "0.25"},
		{12, "12"},
		{0, "0"},
	}
	for _, tc := range cases {
		got := Metric(info.Metric{Key: "load.1", Unit: "count", Value: tc.value})
		if got != tc.want {
			t.Errorf("Metric(%v) = %q, want %q", tc.value, got, tc.want)
		}
	}
}
