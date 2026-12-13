package source

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrUnavailable marks a failure to get data from the upstream course API, as
// opposed to a local problem (database, bug). Callers wrap the upstream error
// with it so the UI can tell users plainly that UW is not answering, instead
// of quietly showing old numbers.
var ErrUnavailable = errors.New("UW course API unavailable")

// downAfter is how many consecutive failed calls mark the upstream as down.
// Each call already retries internally with backoff, so even one failure is
// significant; two avoids flagging a single unlucky request.
const downAfter = 2

// Health tracks whether the upstream API is answering. Safe for concurrent use.
type Health struct {
	mu        sync.Mutex
	failures  int
	downSince time.Time // first failure of the current streak
	lastOK    time.Time
}

// Record notes the outcome of one upstream call. A cancelled context is the
// caller giving up (shutdown, a closed interaction), not an upstream verdict,
// so it is ignored.
func (h *Health) Record(err error) {
	if h == nil || (err != nil && errors.Is(err, context.Canceled)) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err == nil {
		h.failures = 0
		h.downSince = time.Time{}
		h.lastOK = time.Now()
		return
	}
	if h.failures == 0 {
		h.downSince = time.Now()
	}
	h.failures++
}

// Down reports whether the upstream is currently failing, and since when.
func (h *Health) Down() (since time.Time, down bool) {
	if h == nil {
		return time.Time{}, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.failures < downAfter {
		return time.Time{}, false
	}
	return h.downSince, true
}

// Monitored wraps a CourseSource and records every data call's outcome in
// Health.
//
// ScheduledCourseIDs is deliberately not recorded: it 404s for any term whose
// schedule is not yet published, which the term resolver probes routinely, so
// it would report a healthy API as down.
type Monitored struct {
	CourseSource
	Health *Health
}

// NewMonitored wraps src.
func NewMonitored(src CourseSource, h *Health) *Monitored {
	return &Monitored{CourseSource: src, Health: h}
}

func (m *Monitored) CurrentTerm(ctx context.Context) (TermCode, error) {
	t, err := m.CourseSource.CurrentTerm(ctx)
	m.Health.Record(err)
	return t, err
}

func (m *Monitored) Courses(ctx context.Context, term TermCode) ([]Course, error) {
	c, err := m.CourseSource.Courses(ctx, term)
	m.Health.Record(err)
	return c, err
}

func (m *Monitored) CourseSections(ctx context.Context, term TermCode, subject, catalog string) ([]SectionState, error) {
	s, err := m.CourseSource.CourseSections(ctx, term, subject, catalog)
	m.Health.Record(err)
	return s, err
}

func (m *Monitored) CourseInfo(ctx context.Context, term TermCode, subject, catalog string) (*Course, error) {
	c, err := m.CourseSource.CourseInfo(ctx, term, subject, catalog)
	m.Health.Record(err)
	return c, err
}
