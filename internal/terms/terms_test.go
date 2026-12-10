package terms

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/vhzhen/notifco/internal/source"
)

type fakeProber struct {
	mu        sync.Mutex
	current   source.TermCode
	curErr    error
	published map[source.TermCode]bool
	probeErr  map[source.TermCode]error
	probes    []source.TermCode
}

func (f *fakeProber) CurrentTerm(context.Context) (source.TermCode, error) {
	return f.current, f.curErr
}

func (f *fakeProber) ScheduledCourseIDs(_ context.Context, t source.TermCode) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.probes = append(f.probes, t)
	if err := f.probeErr[t]; err != nil {
		return nil, err
	}
	if f.published[t] {
		return []string{"004392"}, nil
	}
	return nil, errors.New("404")
}

func (f *fakeProber) TermName(_ context.Context, t source.TermCode) (string, error) {
	return source.FallbackTermName(t), nil
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func codes(ts []Term) []source.TermCode {
	out := make([]source.TermCode, len(ts))
	for i, t := range ts {
		out[i] = t.Code
	}
	return out
}

func TestRefreshFindsPublishedTermsAndDefaultsToNewest(t *testing.T) {
	// The real state on 2026-12-09: Fall 2026 current, Winter 2027 published,
	// Spring 2027 not yet.
	f := &fakeProber{current: "1269", published: map[source.TermCode]bool{"1269": true, "1271": true}}
	r := New(f, Options{Logger: quiet()})

	added, err := r.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := codes(r.Available()); len(got) != 2 || got[0] != "1269" || got[1] != "1271" {
		t.Fatalf("Available = %v, want [1269 1271]", got)
	}
	if len(added) != 2 {
		t.Errorf("first refresh added %v, want both terms", added)
	}
	if d := r.Default(); d != "1271" {
		t.Errorf("Default = %s, want 1271 (Winter 2027, the newest published)", d)
	}
	av := r.Available()
	if !av[0].Current || av[1].Current {
		t.Errorf("only the first term should be current: %+v", av)
	}
	if av[1].Name != "Winter 2027" || av[1].Short != "W27" {
		t.Errorf("term description = %+v", av[1])
	}
	// It must stop at the first unpublished term rather than probe further.
	for _, p := range f.probes {
		if p == "1279" {
			t.Error("probed past the first unpublished term")
		}
	}
}

func TestRefreshReportsOnlyNewlyPublishedTerms(t *testing.T) {
	f := &fakeProber{current: "1269", published: map[source.TermCode]bool{"1271": true}}
	r := New(f, Options{Logger: quiet()})
	if _, err := r.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	f.published["1275"] = true
	added, err := r.Refresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(added) != 1 || added[0] != "1275" {
		t.Errorf("added = %v, want [1275]", added)
	}
	if d := r.Default(); d != "1275" {
		t.Errorf("Default = %s, want 1275 once Spring 2027 is out", d)
	}
}

func TestPinnedDefault(t *testing.T) {
	f := &fakeProber{current: "1269", published: map[source.TermCode]bool{"1271": true}}

	r := New(f, Options{Pinned: "1269", Logger: quiet()})
	if _, err := r.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if d := r.Default(); d != "1269" {
		t.Errorf("pinned published term: Default = %s, want 1269", d)
	}

	r = New(f, Options{Pinned: "1275", Logger: quiet()})
	if _, err := r.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if d := r.Default(); d != "1271" {
		t.Errorf("pinned unpublished term: Default = %s, want fallback to 1271", d)
	}
}

func TestProbeFailureKeepsAPublishedTerm(t *testing.T) {
	f := &fakeProber{current: "1269", published: map[source.TermCode]bool{"1271": true}}
	r := New(f, Options{Logger: quiet()})
	if _, err := r.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}

	f.probeErr = map[source.TermCode]error{"1271": errors.New("503")}
	if _, err := r.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !r.IsAvailable("1271") {
		t.Error("a UW blip dropped Winter 2027 from the picker")
	}
}

func TestCurrentTermFailureKeepsPreviousSet(t *testing.T) {
	f := &fakeProber{current: "1269", published: map[source.TermCode]bool{"1271": true}}
	r := New(f, Options{Logger: quiet()})
	if _, err := r.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.curErr = errors.New("timeout")
	if _, err := r.Refresh(context.Background()); err == nil {
		t.Fatal("want the error surfaced")
	}
	if len(r.Available()) != 2 {
		t.Errorf("Available = %v after a failed refresh, want the previous two", codes(r.Available()))
	}
}

func TestRollover(t *testing.T) {
	// Jan 1: Winter 2027 becomes current; Fall 2026 drops out.
	f := &fakeProber{current: "1269", published: map[source.TermCode]bool{"1271": true}}
	r := New(f, Options{Logger: quiet()})
	if _, err := r.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.current = "1271"
	if _, err := r.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.IsAvailable("1269") {
		t.Error("ended term still selectable")
	}
	if got := codes(r.Available()); len(got) != 1 || got[0] != "1271" {
		t.Errorf("Available = %v, want [1271]", got)
	}
}
