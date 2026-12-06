package web

import (
	"testing"
	"time"

	"github.com/hutchx86/diy-orchestrator/internal/info"
)

func TestSparkMarksOutageOverBackfilledSamples(t *testing.T) {
	now := time.Now().UTC()
	points := []seriesPoint{
		{At: now.Add(-10 * time.Minute), Value: 1},
		{At: now.Add(-5 * time.Minute), Value: 2},
		{At: now, Value: 3},
	}
	outage := &info.Outage{Start: now.Add(-9 * time.Minute), End: now.Add(-6 * time.Minute)}
	_, _, gaps, label := spark(points, outage)
	if len(gaps) != 1 {
		t.Fatalf("gaps = %+v, want the outage overlay", gaps)
	}
	if gaps[0].Width <= 0 {
		t.Fatalf("outage gap width = %v", gaps[0].Width)
	}
	if label == "" {
		t.Fatal("outage gap has no label")
	}

	_, _, none, _ := spark(points, nil)
	if len(none) != 0 {
		t.Fatalf("gaps without an outage = %+v", none)
	}
}
