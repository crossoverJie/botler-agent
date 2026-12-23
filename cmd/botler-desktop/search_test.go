package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestDateRangeBoundsEmpty(t *testing.T) {
	from, to := dateRangeBounds(ui.DateRange{})
	if from != nil || to != nil {
		t.Fatalf("bounds = (%v, %v), want (nil, nil)", from, to)
	}
}

func TestDateRangeBoundsInclusiveDays(t *testing.T) {
	start := time.Date(2026, 3, 5, 15, 30, 0, 0, time.Local)
	end := time.Date(2026, 3, 7, 8, 0, 0, 0, time.Local)
	from, to := dateRangeBounds(ui.DateRange{Start: start, End: end})
	if from == nil || to == nil {
		t.Fatalf("bounds = (%v, %v), want both set", from, to)
	}
	wantFrom := time.Date(2026, 3, 5, 0, 0, 0, 0, time.Local).UnixMilli()
	wantTo := time.Date(2026, 3, 8, 0, 0, 0, 0, time.Local).UnixMilli() - 1
	if *from != wantFrom || *to != wantTo {
		t.Fatalf("bounds = (%d, %d), want (%d, %d)", *from, *to, wantFrom, wantTo)
	}
}

func TestDateRangeBoundsSingleDay(t *testing.T) {
	day := time.Date(2026, 3, 5, 12, 0, 0, 0, time.Local)
	from, to := dateRangeBounds(ui.DateRange{Start: day})
	if from == nil || to == nil {
		t.Fatalf("bounds = (%v, %v), want both set", from, to)
	}
	wantFrom := time.Date(2026, 3, 5, 0, 0, 0, 0, time.Local).UnixMilli()
	wantTo := time.Date(2026, 3, 6, 0, 0, 0, 0, time.Local).UnixMilli() - 1
	if *from != wantFrom || *to != wantTo {
		t.Fatalf("bounds = (%d, %d), want (%d, %d)", *from, *to, wantFrom, wantTo)
	}
}

func TestDateRangeBoundsOrdersReversedRange(t *testing.T) {
	start := time.Date(2026, 3, 9, 0, 0, 0, 0, time.Local)
	end := time.Date(2026, 3, 2, 0, 0, 0, 0, time.Local)
	from, to := dateRangeBounds(ui.DateRange{Start: start, End: end})
	if from == nil || to == nil {
		t.Fatalf("bounds = (%v, %v), want both set", from, to)
	}
	if *from >= *to {
		t.Fatalf("bounds = (%d, %d), want from before to", *from, *to)
	}
}
