// Package anomaly notices when a cluster is behaving unlike itself.
//
// It learns what normal looks like for each signal (a slowly moving
// average and spread) and scores how far the current value sits outside
// that. Unusual is not the same as unhealthy: a traffic spike on a quiet
// night is unusual and fine. So the score is reported beside health, never
// folded into it.
package anomaly

import (
	"math"
	"sort"
	"time"
)

// Direction says which deviations count.
type Direction int

const (
	// Both flags values unusually high or unusually low.
	Both Direction = iota
	// Up flags only unusually high values.
	Up
)

// Signal describes one measured quantity.
type Signal struct {
	Name string
	// MinSpread is the smallest standard deviation assumed. Without it, a
	// perfectly steady signal would make the tiniest wobble look enormous.
	MinSpread float64
	// RelSpread adds a spread proportional to the baseline, for signals
	// whose natural variation grows with their size.
	RelSpread float64
	Direction Direction
}

// Config tunes the detector.
type Config struct {
	// Disabled turns anomaly detection off.
	Disabled bool `json:"disabled"`
	// LearnFor is how long to observe before reporting anything.
	LearnFor string `json:"learnFor"`
	// Window is how far back "normal" looks, roughly. A persistent change
	// becomes the new normal after a few windows.
	Window string `json:"window"`
	// Threshold is how many standard deviations start to count.
	Threshold float64 `json:"threshold"`
	// Full is how many standard deviations count as fully anomalous.
	Full float64 `json:"full"`
}

// DefaultConfig returns the built-in tuning.
func DefaultConfig() Config {
	return Config{LearnFor: "10m", Window: "30m", Threshold: 3, Full: 6}
}

type baseline struct {
	mean, variance float64
	seen           bool
}

// Result is the outcome of one observation.
type Result struct {
	// Score is the largest per-signal score, 0..1.
	Score float64 `json:"score"`
	// Learning is true while the baseline is still being established.
	Learning bool `json:"learning"`
	// Signals lists the signals that are currently unusual, with scores.
	Signals map[string]float64 `json:"signals,omitempty"`
}

// Detector holds the learned baselines. It is not safe for concurrent use.
type Detector struct {
	signals   []Signal
	base      map[string]*baseline
	learnFor  time.Duration
	window    time.Duration
	threshold float64
	full      float64
	started   time.Time
	last      time.Time
}

// New builds a detector. Invalid or missing settings fall back to defaults.
func New(cfg Config, signals []Signal) *Detector {
	def := DefaultConfig()
	parse := func(s, fallback string) time.Duration {
		if d, err := time.ParseDuration(s); err == nil && d > 0 {
			return d
		}
		d, _ := time.ParseDuration(fallback)
		return d
	}
	d := &Detector{
		signals:   signals,
		base:      map[string]*baseline{},
		learnFor:  parse(cfg.LearnFor, def.LearnFor),
		window:    parse(cfg.Window, def.Window),
		threshold: cfg.Threshold,
		full:      cfg.Full,
	}
	if d.threshold <= 0 {
		d.threshold = def.Threshold
	}
	if d.full <= d.threshold {
		d.full = d.threshold * 2
	}
	return d
}

// Observe scores the values against what has been learned, then learns
// from them. Signals missing from values are skipped, so a source that is
// temporarily unavailable neither raises an anomaly nor distorts its baseline.
func (d *Detector) Observe(now time.Time, values map[string]float64) Result {
	if d.started.IsZero() {
		d.started = now
		d.last = now
	}
	dt := now.Sub(d.last).Seconds()
	d.last = now
	// How much weight this observation gets, so that the result does not
	// depend on how often Observe is called.
	alpha := 1 - math.Exp(-dt/d.window.Seconds())
	res := Result{Learning: now.Sub(d.started) < d.learnFor}

	for _, sig := range d.signals {
		v, ok := values[sig.Name]
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		b := d.base[sig.Name]
		if b == nil {
			b = &baseline{}
			d.base[sig.Name] = b
		}
		if !b.seen {
			b.mean, b.seen = v, true
			continue
		}

		spread := math.Sqrt(b.variance)
		floor := sig.MinSpread + sig.RelSpread*math.Abs(b.mean)
		if spread < floor {
			spread = floor
		}
		diff := v - b.mean
		if !res.Learning && spread > 0 {
			z := diff / spread
			if sig.Direction == Both {
				z = math.Abs(z)
			}
			if score := (z - d.threshold) / (d.full - d.threshold); score > 0 {
				score = math.Min(1, score)
				if res.Signals == nil {
					res.Signals = map[string]float64{}
				}
				res.Signals[sig.Name] = math.Round(score*100) / 100
				res.Score = math.Max(res.Score, score)
			}
		}

		// Exponentially weighted mean and variance.
		b.mean += alpha * diff
		b.variance = (1 - alpha) * (b.variance + alpha*diff*diff)
	}
	return res
}

// Names returns the unusual signals, most unusual first.
func (r Result) Names() []string {
	names := make([]string, 0, len(r.Signals))
	for n := range r.Signals {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		if r.Signals[names[i]] != r.Signals[names[j]] {
			return r.Signals[names[i]] > r.Signals[names[j]]
		}
		return names[i] < names[j]
	})
	return names
}
