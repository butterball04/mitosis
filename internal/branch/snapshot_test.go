package branch

import (
	"testing"
	"time"
)

func TestFormatSnapshotName_Format(t *testing.T) {
	ts := time.Date(2026, 4, 8, 14, 30, 45, 0, time.UTC)
	got := FormatSnapshotName(ts)
	want := "snap-20260408-143045"
	if got != want {
		t.Errorf("FormatSnapshotName() = %q, want %q", got, want)
	}
}

func TestFormatSnapshotName_AlwaysUTC(t *testing.T) {
	// Create a time in US Eastern (UTC-5 in winter)
	eastern := time.FixedZone("EST", -5*60*60)
	ts := time.Date(2026, 1, 15, 20, 0, 0, 0, eastern) // 20:00 EST = 01:00+1 UTC

	got := FormatSnapshotName(ts)
	want := "snap-20260116-010000" // Next day in UTC
	if got != want {
		t.Errorf("FormatSnapshotName() = %q, want %q (should use UTC)", got, want)
	}
}

func TestFormatSnapshotName_LexicographicOrder(t *testing.T) {
	times := []time.Time{
		time.Date(2026, 4, 8, 14, 30, 45, 0, time.UTC),
		time.Date(2026, 4, 8, 14, 30, 46, 0, time.UTC),
		time.Date(2026, 4, 9, 0, 0, 0, 0, time.UTC),
		time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
	}

	for i := 1; i < len(times); i++ {
		prev := FormatSnapshotName(times[i-1])
		curr := FormatSnapshotName(times[i])
		if prev >= curr {
			t.Errorf("snapshot names not in lexicographic order: %q >= %q", prev, curr)
		}
	}
}
