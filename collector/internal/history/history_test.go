package history

import (
	"fmt"
	"testing"
	"time"

	"github.com/yeixio/thrum/collector/internal/collect"
	"github.com/yeixio/thrum/collector/internal/health"
)

var t0 = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func crash(name string) health.Problem {
	return health.Problem{Type: health.PodCrashLooping, Namespace: "app", Name: name}
}

func TestProblemIsRememberedAfterItEnds(t *testing.T) {
	h := New()
	h.Observe(t0, 100, nil)
	h.Observe(t0.Add(time.Minute), 80, []health.Problem{crash("a")})
	got := h.Observe(t0.Add(2*time.Minute), 60, []health.Problem{crash("a")})
	if got[0].Since == nil || !got[0].Since.Equal(t0.Add(time.Minute)) {
		t.Errorf("since = %v, want when it was first seen", got[0].Since)
	}
	h.Observe(t0.Add(3*time.Minute), 100, nil)

	log := h.Log(t0.Add(time.Hour))
	if len(log.Problems) != 1 {
		t.Fatalf("problems: %+v", log.Problems)
	}
	p := log.Problems[0]
	if p.End == nil || !p.End.Equal(t0.Add(3*time.Minute)) || p.LowestHealth != 60 {
		t.Errorf("got %+v", p)
	}
	if n := len(h.Log(t0.Add(7 * time.Hour)).Problems); n != 0 {
		t.Errorf("%d problems left after they expired", n)
	}
}

func TestWhatWasWrongAtStartupHasNoKnownBeginning(t *testing.T) {
	h := New()
	known := t0.Add(-time.Hour)
	node := health.Problem{Type: health.NodeNotReady, Name: "n", Since: &known}
	got := h.Observe(t0, 50, []health.Problem{crash("a"), node})
	if got[0].Since != nil {
		t.Errorf("since = %v, want unknown", got[0].Since)
	}
	if got[1].Since == nil || !got[1].Since.Equal(known) {
		t.Errorf("since = %v, want the cluster's own answer", got[1].Since)
	}
}

func TestShortGapsDoNotSplitAProblem(t *testing.T) {
	h := New()
	h.Observe(t0, 100, nil)
	begin := t0.Add(time.Minute)
	h.Observe(begin, 80, []health.Problem{crash("a")})
	h.Observe(begin.Add(time.Minute), 100, nil)
	got := h.Observe(begin.Add(2*time.Minute), 80, []health.Problem{crash("a")})
	if !got[0].Since.Equal(begin) {
		t.Errorf("since = %v, want %v", got[0].Since, begin)
	}
	if log := h.Log(begin.Add(2 * time.Minute)); len(log.Problems) != 1 || log.Problems[0].End != nil {
		t.Errorf("want one ongoing problem, got %+v", log.Problems)
	}

	h.Observe(begin.Add(3*time.Minute), 100, nil)
	h.Observe(begin.Add(30*time.Minute), 80, []health.Problem{crash("a")})
	log := h.Log(begin.Add(30 * time.Minute))
	if len(log.Problems) != 2 || log.Problems[0].End != nil || log.Problems[1].End == nil {
		t.Errorf("want an ongoing and an ended problem, got %+v", log.Problems)
	}
}

func TestRepeatedEventsAreCounted(t *testing.T) {
	h := New()
	at := func(d time.Duration, name string) {
		h.Event(collect.Event{Type: collect.PodRestart, Namespace: "app", Name: name, Time: t0.Add(d)})
	}
	at(0, "a")
	at(time.Minute, "b")
	at(2*time.Minute, "a")
	at(time.Hour, "a")
	log := h.Log(t0.Add(time.Hour))
	if len(log.Events) != 3 {
		t.Fatalf("events: %+v", log.Events)
	}
	if e := log.Events[1]; e.Name != "a" || e.Count != 2 || !e.FirstTime.Equal(t0) || !e.Time.Equal(t0.Add(2*time.Minute)) {
		t.Errorf("got %+v", e)
	}
}

func TestHistoryIsBounded(t *testing.T) {
	h := New()
	h.Observe(t0, 100, nil)
	var many []health.Problem
	for i := range 2 * maxEntries {
		many = append(many, crash(fmt.Sprint(i)))
		h.Event(collect.Event{Type: collect.PodRestart, Name: fmt.Sprint(i), Time: t0})
	}
	if got := h.Observe(t0.Add(time.Minute), 0, many); len(got) != len(many) {
		t.Errorf("current problems were dropped: %d", len(got))
	}
	h.Observe(t0.Add(2*time.Minute), 100, nil)
	// Ended problems must make way for new ones.
	h.Observe(t0.Add(3*time.Minute), 90, []health.Problem{crash("new")})
	log := h.Log(t0.Add(3 * time.Minute))
	if len(log.Problems) != maxEntries || len(log.Events) != maxEntries || log.Problems[0].Name != "new" {
		t.Errorf("%d problems, %d events, first %q", len(log.Problems), len(log.Events), log.Problems[0].Name)
	}
}
