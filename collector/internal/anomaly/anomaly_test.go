package anomaly

import (
	"math"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

var signals = []Signal{
	{Name: "cpu", MinSpread: 0.04, Direction: Both},
	{Name: "restarts", MinSpread: 0.5, RelSpread: 0.25, Direction: Up},
}

// feed observes value(i) every 2 seconds for the given duration and
// returns the last result and the time after it.
func feed(d *Detector, from time.Time, dur time.Duration, value func(i int) map[string]float64) (Result, time.Time) {
	var r Result
	now := from
	for i := 0; now.Sub(from) < dur; i++ {
		r = d.Observe(now, value(i))
		now = now.Add(2 * time.Second)
	}
	return r, now
}

func steady(i int) map[string]float64 {
	// CPU around 30% with a little ripple, an occasional restart.
	return map[string]float64{"cpu": 0.30 + 0.02*math.Sin(float64(i)/7), "restarts": 0.1}
}

func TestNothingIsReportedWhileLearning(t *testing.T) {
	d := New(DefaultConfig(), signals)
	r, _ := feed(d, t0, 5*time.Minute, func(i int) map[string]float64 {
		return map[string]float64{"cpu": float64(i%2) * 0.9, "restarts": float64(i % 30)}
	})
	if !r.Learning || r.Score != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestSteadyClusterIsNotAnomalous(t *testing.T) {
	d := New(DefaultConfig(), signals)
	now := t0
	for i := 0; i < 3600; i++ { // two hours
		if r := d.Observe(now, steady(i)); r.Score != 0 {
			t.Fatalf("score %v at step %d: %+v", r.Score, i, r)
		}
		now = now.Add(2 * time.Second)
	}
}

func TestSuddenChangeIsAnomalousThenBecomesNormal(t *testing.T) {
	d := New(DefaultConfig(), signals)
	_, now := feed(d, t0, time.Hour, steady)

	spike := func(int) map[string]float64 { return map[string]float64{"cpu": 0.85, "restarts": 0.1} }
	r := d.Observe(now, spike(0))
	if r.Learning || r.Score != 1 || r.Signals["cpu"] != 1 {
		t.Fatalf("spike: %+v", r)
	}
	if _, ok := r.Signals["restarts"]; ok {
		t.Fatalf("restarts did not change and should not be flagged: %+v", r)
	}

	// If the cluster stays at the new level, that becomes normal.
	r, _ = feed(d, now, 3*time.Hour, spike)
	if r.Score != 0 {
		t.Fatalf("after three hours at the new level: %+v", r)
	}
}

func TestDirection(t *testing.T) {
	d := New(DefaultConfig(), signals)
	_, now := feed(d, t0, time.Hour, func(i int) map[string]float64 {
		return map[string]float64{"cpu": 0.6, "restarts": 4}
	})
	// CPU falling off a cliff is unusual. Restarts stopping is not.
	r := d.Observe(now, map[string]float64{"cpu": 0.05, "restarts": 0})
	if r.Signals["cpu"] != 1 {
		t.Fatalf("a sudden drop in cpu should be flagged: %+v", r)
	}
	if _, ok := r.Signals["restarts"]; ok {
		t.Fatalf("fewer restarts should never be flagged: %+v", r)
	}
	// A restart storm is.
	r = d.Observe(now.Add(2*time.Second), map[string]float64{"cpu": 0.6, "restarts": 40})
	if r.Signals["restarts"] != 1 {
		t.Fatalf("restart storm: %+v", r)
	}
}

func TestSmallWobbleOnAFlatSignalIsIgnored(t *testing.T) {
	d := New(DefaultConfig(), signals)
	_, now := feed(d, t0, time.Hour, func(int) map[string]float64 { return map[string]float64{"cpu": 0.30} })
	if r := d.Observe(now, map[string]float64{"cpu": 0.36}); r.Score != 0 {
		t.Fatalf("6 points on a flat signal: %+v", r)
	}
}

func TestMissingSignalsAreSkipped(t *testing.T) {
	d := New(DefaultConfig(), signals)
	_, now := feed(d, t0, time.Hour, steady)
	// The source of "cpu" goes away for a while, then comes back unchanged.
	_, now = feed(d, now, 30*time.Minute, func(int) map[string]float64 { return map[string]float64{"restarts": 0.1} })
	if r := d.Observe(now, steady(0)); r.Score != 0 {
		t.Fatalf("returning signal flagged: %+v", r)
	}
	if r := d.Observe(now, map[string]float64{"cpu": math.NaN()}); r.Score != 0 {
		t.Fatalf("NaN flagged: %+v", r)
	}
}

func TestResultDoesNotDependOnPollingRate(t *testing.T) {
	run := func(step time.Duration) float64 {
		d := New(DefaultConfig(), signals)
		now := t0
		for now.Sub(t0) < time.Hour {
			d.Observe(now, map[string]float64{"cpu": 0.3})
			now = now.Add(step)
		}
		// Twenty minutes at a higher level, then measure what is left.
		end := now.Add(20 * time.Minute)
		for now.Before(end) {
			d.Observe(now, map[string]float64{"cpu": 0.7})
			now = now.Add(step)
		}
		return d.base["cpu"].mean
	}
	fast, slow := run(2*time.Second), run(30*time.Second)
	if math.Abs(fast-slow) > 0.01 {
		t.Fatalf("baseline after the same history: %v at 2s, %v at 30s", fast, slow)
	}
}

func TestConfigFallbacksAndNames(t *testing.T) {
	d := New(Config{LearnFor: "nonsense", Threshold: -1, Full: 0}, signals)
	if d.learnFor != 10*time.Minute || d.threshold != 3 || d.full != 6 {
		t.Fatalf("%+v", d)
	}
	r := Result{Signals: map[string]float64{"a": 0.2, "b": 0.9, "c": 0.2}}
	if got := r.Names(); got[0] != "b" || got[1] != "a" || got[2] != "c" {
		t.Fatalf("%v", got)
	}
}
