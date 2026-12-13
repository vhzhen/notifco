package discord

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/vhzhen/notifco/internal/source"
)

type fakeHealth struct {
	since time.Time
	down  bool
}

func (f fakeHealth) Down() (time.Time, bool) { return f.since, f.down }

// TestErrorViewNeverLeaksInternals: raw errors can carry hosts and SQL, and
// replies are seen by the public.
func TestErrorViewNeverLeaksInternals(t *testing.T) {
	err := errors.New("store: upsert user: dial tcp 10.0.0.5:5432: connection refused")
	desc := errorView(err).embed.Description
	if strings.Contains(desc, "10.0.0.5") || strings.Contains(desc, "store:") {
		t.Errorf("error reply leaks internals: %q", desc)
	}
}

// TestErrorViewNamesUpstreamOutage: when UW is the problem, the reply says so.
func TestErrorViewNamesUpstreamOutage(t *testing.T) {
	err := fmt.Errorf("%w: %w", source.ErrUnavailable, errors.New("uwapi: status 503"))
	if title := errorView(err).embed.Title; !strings.Contains(title, "isn't responding") {
		t.Errorf("upstream outage not named: %q", title)
	}
}

func TestUpstreamWarning(t *testing.T) {
	observed := time.Unix(1_800_000_000, 0)

	up := &Bot{opts: Options{Health: fakeHealth{}}, log: slog.Default()}
	if w := up.upstreamWarning(false, observed); w != "" {
		t.Errorf("no warning expected while UW is up, got %q", w)
	}
	if w := up.upstreamWarning(true, observed); !strings.Contains(w, "<t:1800000000:R>") {
		t.Errorf("a failed fetch must warn and say how old the counts are, got %q", w)
	}

	since := time.Unix(1_799_999_000, 0)
	down := &Bot{opts: Options{Health: fakeHealth{since: since, down: true}}, log: slog.Default()}
	w := down.upstreamWarning(false, observed)
	if !strings.Contains(w, "isn't responding") || !strings.Contains(w, "<t:1799999000:R>") {
		t.Errorf("an ongoing outage must be reported with its start, got %q", w)
	}

	none := &Bot{log: slog.Default()}
	if w := none.upstreamWarning(false, observed); w != "" {
		t.Errorf("no health tracker and no failed fetch means no warning, got %q", w)
	}
}

func TestWithWarningPrependsWithoutMutating(t *testing.T) {
	orig := noticeView(colorNeutral, "Title", "Body")
	got := withWarning(orig, "careful")
	if !strings.HasPrefix(got.embed.Description, "careful\n\n") || !strings.HasSuffix(got.embed.Description, "Body") {
		t.Errorf("warning not prepended: %q", got.embed.Description)
	}
	if orig.embed.Description != "Body" {
		t.Errorf("original view was mutated: %q", orig.embed.Description)
	}
	if same := withWarning(orig, ""); same.embed != orig.embed {
		t.Error("an empty warning should return the view unchanged")
	}
	if empty := withWarning(view{}, "x"); empty.embed != nil {
		t.Error("an empty view must stay empty")
	}
}
