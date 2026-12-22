// Package history remembers what recently went wrong in a cluster, so that
// a sound someone heard an hour ago can still be explained. It lives in
// memory and starts empty whenever the collector does.
package history

import (
	"slices"
	"sync"
	"time"

	"github.com/yeixio/thrum/collector/internal/collect"
	"github.com/yeixio/thrum/collector/internal/health"
)

const (
	// Keep is how long something stays in the history after it ended.
	Keep = 6 * time.Hour
	// rejoin is how soon a problem must come back to count as the same one.
	// A crash looping pod looks fine for a moment between crashes.
	rejoin = 10 * time.Minute
	// maxEntries bounds problems and events, separately.
	maxEntries = 500
)

// Problem is a problem that is happening or has ended.
type Problem struct {
	health.Problem
	// FirstSeen is when the collector noticed it, which can be later than Since.
	FirstSeen time.Time `json:"firstSeen"`
	// End is when it was last gone, or nil while it is happening.
	End *time.Time `json:"end,omitempty"`
	// LowestHealth is the lowest score the cluster had while it lasted.
	LowestHealth float64 `json:"lowestHealth"`
}

// Event is a cluster event. Repeats in quick succession are counted together.
type Event struct {
	collect.Event           // Time is when it last happened.
	FirstTime     time.Time `json:"firstTime"`
	Count         int       `json:"count"`
}

// Log is the published history. Both lists are newest first.
type Log struct {
	// Start is when the collector began watching.
	Start    time.Time `json:"start"`
	Problems []Problem `json:"problems"`
	Events   []Event   `json:"events"`
}

type key struct {
	kind            health.ProblemType
	namespace, name string
}

// History is safe for concurrent use.
type History struct {
	mu       sync.Mutex
	start    time.Time
	problems map[key]*Problem // the latest occurrence of each
	older    []Problem        // earlier occurrences, all ended
	events   []Event          // oldest first
}

// New returns an empty history.
func New() *History { return &History{problems: map[key]*Problem{}} }

// Observe records the problems present now. It returns them with Since
// filled in for those the collector saw begin.
func (h *History) Observe(now time.Time, score float64, current []health.Problem) []health.Problem {
	h.mu.Lock()
	defer h.mu.Unlock()
	now = now.UTC()
	first := h.start.IsZero()
	if first {
		h.start = now
	}
	h.expire(now)

	out := make([]health.Problem, 0, len(current))
	present := make(map[key]bool, len(current))
	for _, p := range current {
		k := key{p.Type, p.Namespace, p.Name}
		present[k] = true
		rec := h.problems[k]
		if rec != nil && rec.End != nil && now.Sub(*rec.End) > rejoin {
			h.older = append(h.older, *rec)
			delete(h.problems, k)
			rec = nil
		}
		if rec == nil {
			// What was already wrong at startup began at some unknown time.
			if p.Since == nil && !first {
				p.Since = &now
			}
			rec = &Problem{Problem: p, FirstSeen: now, LowestHealth: score}
			if h.makeRoom() {
				h.problems[k] = rec
			}
		} else {
			// It may have come back, so when it first began still holds.
			if rec.Since != nil {
				p.Since = rec.Since
			}
			rec.Problem, rec.End = p, nil
			rec.LowestHealth = min(rec.LowestHealth, score)
		}
		out = append(out, p)
	}
	for k, rec := range h.problems {
		if !present[k] && rec.End == nil {
			end := now
			rec.End = &end
		}
	}
	return out
}

// makeRoom drops the problem that ended longest ago if the history is full.
// It returns false when every problem in it is still happening.
func (h *History) makeRoom() bool {
	if len(h.problems) < maxEntries {
		return true
	}
	var oldest *key
	for k, rec := range h.problems {
		if rec.End != nil && (oldest == nil || rec.End.Before(*h.problems[*oldest].End)) {
			oldest = &k
		}
	}
	if oldest == nil {
		return false
	}
	delete(h.problems, *oldest)
	return true
}

// Event records a cluster event.
func (h *History) Event(e collect.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e.Time = e.Time.UTC()
	for i := len(h.events) - 1; i >= 0; i-- {
		old := h.events[i]
		if e.Time.Sub(old.Time) > rejoin {
			break
		}
		if old.Type == e.Type && old.Namespace == e.Namespace && old.Name == e.Name {
			old.Time = e.Time
			old.Count++
			h.events = append(slices.Delete(h.events, i, i+1), old)
			return
		}
	}
	h.events = append(h.events, Event{Event: e, FirstTime: e.Time, Count: 1})
	if extra := len(h.events) - maxEntries; extra > 0 {
		h.events = slices.Delete(h.events, 0, extra)
	}
}

// expire forgets what ended too long ago.
func (h *History) expire(now time.Time) {
	old := func(t time.Time) bool { return now.Sub(t) > Keep }
	for k, rec := range h.problems {
		if rec.End != nil && old(*rec.End) {
			delete(h.problems, k)
		}
	}
	h.older = slices.DeleteFunc(h.older, func(p Problem) bool { return old(*p.End) })
	if extra := len(h.older) - maxEntries; extra > 0 {
		h.older = slices.Delete(h.older, 0, extra)
	}
	h.events = slices.DeleteFunc(h.events, func(e Event) bool { return old(e.Time) })
}

// Log returns a copy of the history.
func (h *History) Log(now time.Time) Log {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.expire(now)
	l := Log{Start: h.start, Problems: slices.Clone(h.older), Events: slices.Clone(h.events)}
	for _, rec := range h.problems {
		l.Problems = append(l.Problems, *rec)
	}
	// Ongoing problems first, then the ones that ended last.
	at := func(p Problem) time.Time {
		if p.End == nil {
			return now.Add(Keep)
		}
		return *p.End
	}
	slices.SortFunc(l.Problems, func(a, b Problem) int {
		if d := at(b).Compare(at(a)); d != 0 {
			return d
		}
		return b.FirstSeen.Compare(a.FirstSeen)
	})
	slices.Reverse(l.Events)
	if l.Problems == nil {
		l.Problems = []Problem{}
	}
	if l.Events == nil {
		l.Events = []Event{}
	}
	return l
}
