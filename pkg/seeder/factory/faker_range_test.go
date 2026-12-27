package factory

import (
	"math"
	"testing"
	"time"
)

func TestEmail_FewDuplicates(t *testing.T) {
	f := NewFaker(1)
	seen := make(map[string]bool)
	for i := 0; i < 1000; i++ {
		email := f.Email()
		if seen[email] {
			t.Fatalf("%s repeated after %d addresses", email, i)
		}
		seen[email] = true
	}
}

func TestDateBetween_ExtremeRanges(t *testing.T) {
	f := NewFaker(1)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if got := f.DateBetween(start, start.Add(time.Millisecond)); !got.Equal(start) {
		t.Errorf("less than a second apart: got %v, want %v", got, start)
	}

	// More than a time.Duration can hold.
	start = time.Date(1600, 1, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	late := 0
	for i := 0; i < 1000; i++ {
		got := f.DateBetween(start, end)
		if got.Before(start) || got.After(end) {
			t.Fatalf("%v is not between %v and %v", got, start, end)
		}
		if got.Year() > 1900 {
			late++
		}
	}
	if late == 0 {
		t.Error("no date after 1900: the range was cut off")
	}
}

func TestIntBetween_ExtremeRanges(t *testing.T) {
	f := NewFaker(1)
	for _, r := range [][2]int{{0, math.MaxInt}, {math.MinInt, math.MaxInt}, {math.MinInt, 0}, {-5, 5}, {math.MaxInt - 1, math.MaxInt}} {
		for i := 0; i < 100; i++ {
			if got := f.IntBetween(r[0], r[1]); got < r[0] || got > r[1] {
				t.Fatalf("IntBetween(%d, %d) = %d", r[0], r[1], got)
			}
		}
	}
}
