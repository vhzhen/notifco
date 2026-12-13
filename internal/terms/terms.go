// Package terms works out which UW terms users can search and watch.
//
// The API has no "published terms" endpoint. Terms lists every term from 1970
// to five years out whether or not it has classes, and Terms/{code} answers for
// any code. What does tell is ClassSchedules/{term}: it returns the scheduled
// courseIds once a term's schedule is published and 404s before. Measured
// 2026-12-09: Fall 2026 (current) 2179, Winter 2027 2116, Spring 2027 404.
//
// So the resolver takes Terms/current and probes the next few terms, one cheap
// request each, and refreshes on an interval because the registrar publishes a
// new term without notice.
package terms

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/vhzhen/notifco/internal/source"
)

// Prober is the slice of source.CourseSource the resolver needs.
type Prober interface {
	CurrentTerm(ctx context.Context) (source.TermCode, error)
	ScheduledCourseIDs(ctx context.Context, term source.TermCode) ([]string, error)
	TermName(ctx context.Context, term source.TermCode) (string, error)
}

// Term is one selectable term.
type Term struct {
	Code    source.TermCode
	Name    string // "Winter 2027"
	Short   string // "W27"
	Current bool   // the term in progress
}

// DefaultLookahead is how many terms past the current one are probed. UW
// publishes at most one term ahead in practice; two leaves room.
const DefaultLookahead = 2

// Options configures a Resolver.
type Options struct {
	// Pinned, when set and published, is the default term instead of the
	// newest published one.
	Pinned    source.TermCode
	Lookahead int
	Logger    *slog.Logger
}

// Resolver holds the current set of published terms. Safe for concurrent use.
type Resolver struct {
	src  Prober
	opts Options
	log  *slog.Logger

	mu    sync.RWMutex
	terms []Term // chronological: current first, then later terms
}

// New builds a Resolver. Call Refresh before relying on it.
func New(src Prober, opts Options) *Resolver {
	if opts.Lookahead <= 0 {
		opts.Lookahead = DefaultLookahead
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Resolver{src: src, opts: opts, log: opts.Logger}
}

// Refresh re-resolves the published terms. It returns the terms that were not
// published before this call (all of them on the first call), so the caller
// can seed their catalogs.
//
// On failure the previous set is kept: a blip at UW must not make a term
// vanish from the picker.
func (r *Resolver) Refresh(ctx context.Context) ([]source.TermCode, error) {
	cur, err := r.src.CurrentTerm(ctx)
	if err != nil {
		return nil, err
	}

	r.mu.RLock()
	before := make(map[source.TermCode]bool, len(r.terms))
	for _, t := range r.terms {
		before[t.Code] = true
	}
	r.mu.RUnlock()

	// The current term is always offered: the bot has worked on it from the
	// start, and its schedule is published by definition.
	next := []Term{r.describe(ctx, cur, true)}
	t := cur
	for i := 0; i < r.opts.Lookahead; i++ {
		t = source.NextTerm(t)
		if t == "" {
			break
		}
		ids, err := r.src.ScheduledCourseIDs(ctx, t)
		switch {
		case err == nil && len(ids) > 0:
			next = append(next, r.describe(ctx, t, false))
		case err != nil && before[t]:
			// Was published, probe failed: keep it rather than flap.
			r.log.Warn("term probe failed; keeping it", "term", t, "err", err)
			next = append(next, r.describe(ctx, t, false))
		}
		// Unpublished terms are not a gap UW skips over, so stop at the first.
		if len(next) == i+1 {
			break
		}
	}

	var added []source.TermCode
	for _, t := range next {
		if !before[t.Code] {
			added = append(added, t.Code)
		}
	}

	r.mu.Lock()
	r.terms = next
	r.mu.Unlock()

	if len(added) > 0 || len(before) != len(next) {
		codes := make([]string, len(next))
		for i, t := range next {
			codes[i] = t.Short
		}
		r.log.Info("published terms", "terms", codes, "default", r.Default())
	}
	if r.opts.Pinned != "" && !r.IsAvailable(r.opts.Pinned) {
		r.log.Warn("pinned default term is not published; using the newest published term",
			"pinned", r.opts.Pinned)
	}
	return added, nil
}

func (r *Resolver) describe(ctx context.Context, code source.TermCode, current bool) Term {
	name, err := r.src.TermName(ctx, code)
	if err != nil || name == "" {
		name = source.FallbackTermName(code)
	}
	return Term{Code: code, Name: name, Short: source.ShortTermName(code), Current: current}
}

// retryAfterFailure is how soon Run tries again after a failed refresh. Much
// shorter than the normal interval: a failure at boot leaves the picker empty
// until a refresh succeeds.
const retryAfterFailure = time.Minute

// Run refreshes every interval until ctx ends, calling onAdded for each term
// that becomes published. After a failed refresh it retries sooner.
func (r *Resolver) Run(ctx context.Context, every time.Duration, onAdded func(context.Context, source.TermCode)) {
	wait := every
	if len(r.Available()) == 0 && retryAfterFailure < every {
		wait = retryAfterFailure
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		added, err := r.Refresh(ctx)
		if err != nil {
			r.log.Warn("term refresh failed", "err", err)
			wait = min(retryAfterFailure, every)
			continue
		}
		wait = every
		if onAdded != nil {
			for _, t := range added {
				onAdded(ctx, t)
			}
		}
	}
}

// Available returns the published terms, current first.
func (r *Resolver) Available() []Term {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]Term(nil), r.terms...)
}

// IsAvailable reports whether a term is currently published.
func (r *Resolver) IsAvailable(code source.TermCode) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, t := range r.terms {
		if t.Code == code {
			return true
		}
	}
	return false
}

// Default is the term a user sees until they pick one: the pinned term if it
// is published, otherwise the newest published term. Students use notifco to
// get into next term's classes, so the newest term is the useful one.
func (r *Resolver) Default() source.TermCode {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.terms) == 0 {
		return r.opts.Pinned
	}
	if r.opts.Pinned != "" {
		for _, t := range r.terms {
			if t.Code == r.opts.Pinned {
				return t.Code
			}
		}
	}
	return r.terms[len(r.terms)-1].Code
}
