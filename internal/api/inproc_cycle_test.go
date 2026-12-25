package api

import (
	"testing"
	"time"
)

func TestRefreshCycle(t *testing.T) {
	for interval, want := range map[time.Duration]time.Duration{
		0:                0,
		2 * time.Minute:  2 * time.Minute,
		10 * time.Minute: 5 * time.Minute,
		time.Hour:        15 * time.Minute,
	} {
		if got := refreshCycle(interval); got != want {
			t.Errorf("refreshCycle(%v) = %v, want %v", interval, got, want)
		}
	}
}

func TestEnrichUntil(t *testing.T) {
	start := time.Unix(1000, 0)
	if got := enrichUntil(start, start, 0); !got.IsZero() {
		t.Errorf("no cadence: limit = %v, want none", got)
	}
	if got := enrichUntil(start, start.Add(time.Minute), time.Hour); !got.Equal(start.Add(time.Hour)) {
		t.Errorf("limit = %v, want the next cycle's start", got)
	}
	late := start.Add(3 * time.Hour)
	if got := enrichUntil(start, late, time.Hour); !got.Equal(late.Add(minEnrichTime)) {
		t.Errorf("after a long refresh: limit = %v, want %v from now", got, minEnrichTime)
	}
}
