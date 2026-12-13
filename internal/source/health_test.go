package source

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestHealthDownAfterConsecutiveFailures(t *testing.T) {
	var h Health
	boom := errors.New("boom")

	if _, down := h.Down(); down {
		t.Fatal("a fresh tracker must not report down")
	}
	h.Record(boom)
	if _, down := h.Down(); down {
		t.Fatal("one failure must not report down")
	}
	h.Record(boom)
	since, down := h.Down()
	if !down || since.IsZero() {
		t.Fatalf("two failures should report down with a start time, got (%v, %v)", since, down)
	}
	h.Record(nil)
	if _, down := h.Down(); down {
		t.Fatal("a success must clear the down state")
	}
}

func TestHealthIgnoresCancellation(t *testing.T) {
	var h Health
	for i := 0; i < 5; i++ {
		h.Record(context.Canceled)
	}
	if _, down := h.Down(); down {
		t.Fatal("cancelled calls are the caller giving up, not the API failing")
	}
}

func TestTermForDate(t *testing.T) {
	cases := map[string]TermCode{
		"2026-01-05": "1261", "2026-04-30": "1261",
		"2026-05-01": "1265", "2026-08-31": "1265",
		"2026-09-01": "1269", "2026-12-31": "1269",
		"2027-01-01": "1271",
	}
	for day, want := range cases {
		d, err := time.Parse("2006-01-02", day)
		if err != nil {
			t.Fatal(err)
		}
		if got := TermForDate(d); got != want {
			t.Errorf("TermForDate(%s) = %s, want %s", day, got, want)
		}
	}
}

func TestHealthNilIsUp(t *testing.T) {
	var h *Health
	if _, down := h.Down(); down {
		t.Fatal("a nil tracker reports up")
	}
}
