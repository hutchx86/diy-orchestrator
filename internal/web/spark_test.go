package web

import (
	"testing"
	"time"
)

func TestSparkDoesNotOverlayOutageOnBackfilledSamples(t *testing.T) {
	now := time.Now().UTC()
	points := []seriesPoint{
		{At: now.Add(-10 * time.Minute), Value: 1},
		{At: now.Add(-5 * time.Minute), Value: 2},
		{At: now, Value: 3},
	}
	_, _, gaps, label := spark(points)
	if len(gaps) != 0 {
		t.Fatalf("backfilled samples produced gaps: %+v", gaps)
	}
	if label != "" {
		t.Fatalf("backfilled samples produced gap label %q", label)
	}
}

func TestSparkMarksActualSampleGap(t *testing.T) {
	now := time.Now().UTC()
	points := []seriesPoint{
		{At: now.Add(-60 * time.Minute), Value: 1},
		{At: now.Add(-55 * time.Minute), Value: 2},
		{At: now, Value: 3},
	}
	_, _, gaps, label := spark(points)
	if len(gaps) != 1 || gaps[0].Width <= 0 {
		t.Fatalf("gaps = %+v, want one real gap", gaps)
	}
	if label == "" {
		t.Fatal("real gap has no label")
	}
}
