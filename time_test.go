package kit

import (
	"testing"
	"time"
)

func TestTimeHelpers(t *testing.T) {
	if got := MonthStart(time.Date(2026, 12, 31, 23, 59, 0, 0, time.FixedZone("x", -3600*5))); !got.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatal(got)
	}
	if tm, err := ParseTime("2026-12-14T23:20:37.017344382Z"); err != nil || tm.Year() != 2026 {
		t.Fatal(err)
	}
	if tm, err := ParseTime(""); err != nil || !tm.IsZero() {
		t.Fatal(err)
	}
	if _, err := ParseTime("yesterday"); err == nil {
		t.Fatal("bad time accepted")
	}
}

func TestParseTimeAndMonthStartEdges(t *testing.T) {
	if got, err := ParseTime(""); err != nil || !got.IsZero() {
		t.Errorf("empty: %v %v", got, err)
	}
	if got, err := ParseTime("2026-12-15T13:00:00.123456Z"); err != nil || got.Unix() != 1797339600 {
		t.Errorf("fractional seconds: %v %v", got, err)
	}
	if got, err := ParseTime("2026-12-15T14:00:00+01:00"); err != nil || got.Unix() != 1797339600 {
		t.Errorf("offset: %v %v", got, err)
	}
	for _, bad := range []string{"2026-12-15", "yesterday", "1797339600"} {
		if _, err := ParseTime(bad); err == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
	// 00:30 on the 1st in Warsaw is still the last day of the previous month in UTC.
	warsaw := time.FixedZone("CET", 3600)
	got := MonthStart(time.Date(2027, 1, 1, 0, 30, 0, 0, warsaw))
	if want := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("month start across the zone: %v", got)
	}
}
