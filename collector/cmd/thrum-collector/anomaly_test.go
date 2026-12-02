package main

import (
	"testing"
	"time"

	"github.com/yeixio/thrum/collector/internal/anomaly"
	"github.com/yeixio/thrum/collector/internal/health"
)

func TestAnomalyTracker(t *testing.T) {
	tr := &anomalyTracker{det: anomaly.New(anomaly.Config{LearnFor: "1m"}, anomalySignals)}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	snap := health.Snapshot{MetricsAvailable: true, APIReachable: true, APILatencyMS: 20}
	st := health.State{Load: health.Load{CPU: 0.3, Memory: 0.5}}

	var res anomaly.Result
	for i := 0; i < 900; i++ { // 30 quiet minutes
		res = tr.observe(now, st, snap)
		now = now.Add(2 * time.Second)
	}
	if res.Learning || res.Score != 0 {
		t.Fatalf("quiet period: %+v", res)
	}

	// One ordinary restart is not an anomaly.
	snap.RestartsTotal = 1
	if res = tr.observe(now, st, snap); res.Score != 0 {
		t.Fatalf("single restart: %+v", res)
	}

	// Network was never measured (no Prometheus), so a zero there must
	// not count, and a restart burst must.
	snap.RestartsTotal = 31
	now = now.Add(2 * time.Second)
	res = tr.observe(now, st, snap)
	if res.Signals["restarts"] != 1 {
		t.Fatalf("restart burst: %+v", res)
	}
	if _, ok := res.Signals["network"]; ok {
		t.Fatalf("unmeasured network flagged: %+v", res)
	}

	// The burst leaves the trailing window after five minutes.
	for i := 0; i < 160; i++ {
		now = now.Add(2 * time.Second)
		res = tr.observe(now, st, snap)
	}
	if _, ok := res.Signals["restarts"]; ok {
		t.Fatalf("burst should have left the window: %+v", res)
	}

	// A slow API server stands out against a 20 ms baseline.
	snap.APILatencyMS = 900
	now = now.Add(2 * time.Second)
	if res = tr.observe(now, st, snap); res.Signals["apiLatency"] != 1 {
		t.Fatalf("slow api: %+v", res)
	}
}
