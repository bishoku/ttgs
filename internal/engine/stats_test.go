package engine

import (
	"math"
	"testing"
)

func TestPairedQuantiles(t *testing.T) {
	a := []Sample{{B: 10, S: 60, W: 1}, {B: 100, S: 100, W: 1}}
	s := Summarize(a, true)
	if s.MeanDelta != 25 || s.BaselineMean != 55 || s.SimulatedMean != 80 || s.Slowed != 1 || s.P95Change != 0 || s.Delta.P95 != 50 || s.CI95 != nil || s.Baseline.P99 != nil {
		t.Fatal(s)
	}
	a[1].W = 10
	s = Summarize(a, true)
	if math.Abs(s.MeanDelta-50.0/11) > 1e-12 || math.Abs(s.BaselineMean-1010.0/11) > 1e-12 || s.Slowed != 1 {
		t.Fatal(s)
	}
}
