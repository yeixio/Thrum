// thrum-collector watches a Kubernetes cluster with read-only access and
// publishes a normalized health state for the Thrum sound engine.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	metricsclient "k8s.io/metrics/pkg/client/clientset/versioned"
	"sigs.k8s.io/yaml"

	"github.com/yeixio/thrum/collector/internal/anomaly"
	"github.com/yeixio/thrum/collector/internal/collect"
	"github.com/yeixio/thrum/collector/internal/health"
	"github.com/yeixio/thrum/collector/internal/history"
	"github.com/yeixio/thrum/collector/internal/prom"
	"github.com/yeixio/thrum/collector/internal/server"
)

// fileConfig is the optional YAML configuration. Flags override it.
type fileConfig struct {
	Listen            string         `json:"listen"`
	Interval          string         `json:"interval"`
	Namespace         string         `json:"namespace"`
	ExcludeNamespaces []string       `json:"excludeNamespaces"`
	PendingGrace      string         `json:"pendingGrace"`
	AllowOrigins      []string       `json:"allowOrigins"`
	Health            *health.Config `json:"health"`
	Prometheus        prom.Config    `json:"prometheus"`
	Anomaly           anomaly.Config `json:"anomaly"`
}

// anomalySignals are the quantities whose normal range is learned.
// Load can be unusual in either direction (traffic vanishing is as odd as
// a spike). Restarts and API latency only matter when they rise.
var anomalySignals = []anomaly.Signal{
	{Name: "cpu", MinSpread: 0.04, Direction: anomaly.Both},
	{Name: "memory", MinSpread: 0.04, Direction: anomaly.Both},
	{Name: "network", MinSpread: 0.06, Direction: anomaly.Both},
	{Name: "disk", MinSpread: 0.06, Direction: anomaly.Both},
	{Name: "restarts", MinSpread: 0.5, RelSpread: 0.25, Direction: anomaly.Up},
	{Name: "apiLatency", MinSpread: 25, RelSpread: 0.25, Direction: anomaly.Up},
}

// anomalyTracker feeds each observation to the detector.
type anomalyTracker struct {
	det *anomaly.Detector
	// Recent restart totals, oldest first, for a trailing-window rate.
	history []restartSample
}

type restartSample struct {
	at    time.Time
	total int64
}

// restartWindow is how far back the restart rate looks. Measuring over a
// window keeps one ordinary restart from reading as a storm.
const restartWindow = 5 * time.Minute

// restartRate returns restarts per minute over the trailing window.
func (a *anomalyTracker) restartRate(now time.Time, total int64) float64 {
	a.history = append(a.history, restartSample{now, total})
	for len(a.history) > 1 && now.Sub(a.history[1].at) >= restartWindow {
		a.history = a.history[1:]
	}
	oldest := a.history[0]
	// Until a full minute has passed, assume one, so that the first few
	// seconds do not turn a single restart into a huge rate.
	minutes := math.Max(1, now.Sub(oldest.at).Minutes())
	return float64(total-oldest.total) / minutes
}

func (a *anomalyTracker) observe(now time.Time, st health.State, snap health.Snapshot) anomaly.Result {
	values := map[string]float64{}
	// Only feed signals that were actually measured, so that a missing
	// source is not mistaken for a drop to zero.
	if snap.MetricsAvailable || (snap.PrometheusAvailable && snap.HasUsageFractions) {
		values["cpu"], values["memory"] = st.Load.CPU, st.Load.Memory
	}
	if snap.PrometheusAvailable {
		values["network"], values["disk"] = st.Load.Network, st.Load.Disk
	}
	if snap.APIReachable {
		values["apiLatency"] = snap.APILatencyMS
	}
	values["restarts"] = a.restartRate(now, snap.RestartsTotal)
	return a.det.Observe(now, values)
}

// maxProblems limits how many problems each update carries. In a large
// outage nobody reads further, and updates go out every couple of seconds.
const maxProblems = 50

func main() {
	if err := run(); err != nil {
		log.Fatalf("thrum-collector: %v", err)
	}
}

func run() error {
	var (
		kubeconfig = flag.String("kubeconfig", "", "path to a kubeconfig file (default: $KUBECONFIG, then ~/.kube/config)")
		kubeCtx    = flag.String("context", "", "kubeconfig context to use (default: the current context)")
		configPath = flag.String("config", "", "path to a YAML config file (default: thrum/collector.yaml in your user config directory, if it exists)")
		listen     = flag.String("listen", "", "address to serve on (default 127.0.0.1:7878)")
		interval   = flag.Duration("interval", 0, "how often to publish state (default 2s)")
		namespace  = flag.String("namespace", "", "watch pods and deployments in this namespace only")
		exclude    = flag.String("exclude-namespaces", "", "comma-separated namespaces to ignore")
		once       = flag.Bool("once", false, "print the current state as JSON and exit")
		promURL    = flag.String("prometheus-url", "", "Prometheus address for network and disk activity, for example http://localhost:9090")
		listCtx    = flag.Bool("list-contexts", false, "print the kubeconfig contexts as JSON and exit")
	)
	flag.Parse()

	if *listCtx {
		return printContexts(*kubeconfig)
	}

	cfg := fileConfig{}
	hcfg := health.DefaultConfig()
	if *configPath == "" {
		// The desktop app starts the collector with no flags, so settings
		// like the Prometheus address live in a well-known file.
		if dir, err := os.UserConfigDir(); err == nil {
			candidate := filepath.Join(dir, "thrum", "collector.yaml")
			if _, err := os.Stat(candidate); err == nil {
				*configPath = candidate
				log.Printf("using config %s", candidate)
			}
		}
	}
	if *configPath != "" {
		raw, err := os.ReadFile(*configPath)
		if err != nil {
			return err
		}
		cfg.Health = &hcfg // unmarshal on top of the defaults
		if err := yaml.UnmarshalStrict(raw, &cfg); err != nil {
			return fmt.Errorf("%s: %w", *configPath, err)
		}
	}
	addr := firstNonEmpty(*listen, cfg.Listen, "127.0.0.1:7878")
	every, err := duration(*interval, cfg.Interval, 2*time.Second)
	if err != nil {
		return fmt.Errorf("interval: %w", err)
	}
	grace, err := duration(0, cfg.PendingGrace, 90*time.Second)
	if err != nil {
		return fmt.Errorf("pendingGrace: %w", err)
	}
	ns := firstNonEmpty(*namespace, cfg.Namespace)
	excluded := cfg.ExcludeNamespaces
	if *exclude != "" {
		excluded = strings.Split(*exclude, ",")
	}

	token := os.Getenv("THRUM_TOKEN")
	if !*once && token == "" && !isLoopback(addr) {
		return errors.New("refusing to serve on a non-loopback address without THRUM_TOKEN set")
	}

	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = *kubeconfig
	loader := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{CurrentContext: *kubeCtx})
	restCfg, err := loader.ClientConfig()
	if err != nil {
		return fmt.Errorf("loading kubeconfig: %w", err)
	}
	restCfg.UserAgent = "thrum-collector"
	clusterName := *kubeCtx
	if clusterName == "" {
		if raw, err := loader.RawConfig(); err == nil {
			clusterName = raw.CurrentContext
		}
	}

	client, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return err
	}
	metrics, err := metricsclient.NewForConfig(restCfg)
	if err != nil {
		return err
	}

	probe := func(ctx context.Context) (time.Duration, error) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		start := time.Now()
		_, err := client.Discovery().RESTClient().Get().AbsPath("/readyz").DoRaw(ctx)
		return time.Since(start), err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var promSource *collect.PrometheusSource
	if *promURL != "" {
		cfg.Prometheus.URL = *promURL
	}
	if cfg.Prometheus.URL != "" {
		pc, err := prom.NewClient(cfg.Prometheus)
		if err != nil {
			return err
		}
		promSource = collect.NewPrometheusSource(pc, cfg.Prometheus)
	}

	col := collect.New(client, metrics, collect.Options{
		Prometheus:        promSource,
		Namespace:         ns,
		ExcludeNamespaces: excluded,
		PendingGrace:      grace,
		Probe:             probe,
	})
	log.Printf("connecting to %q (read-only)", clusterName)
	if !col.Start(ctx) {
		return errors.New("could not sync with the cluster")
	}

	var tracker *anomalyTracker
	if !cfg.Anomaly.Disabled {
		tracker = &anomalyTracker{det: anomaly.New(cfg.Anomaly, anomalySignals)}
	}
	past := history.New()
	observe := func() (server.Payload, error) {
		snap, err := col.Snapshot(ctx)
		if err != nil {
			return server.Payload{}, err
		}
		now := time.Now()
		p := server.Payload{Cluster: clusterName, Time: now.UTC(), State: health.Evaluate(snap, hcfg), Detail: snap}
		// The history sees every problem, not just those that are sent.
		problems := past.Observe(now, p.State.Health, health.Problems(snap, p.State))
		p.ProblemsTotal = len(problems)
		p.Problems = problems[:min(len(problems), maxProblems)]
		if tracker != nil {
			res := tracker.observe(now, p.State, snap)
			p.State.Anomaly = res.Score
			p.Anomaly = &res
		}
		return p, nil
	}

	if *once {
		p, err := observe()
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(p)
	}

	hub := server.NewHub()
	hub.Token = token
	hub.AllowOrigins = cfg.AllowOrigins
	hub.History = func() any { return past.Log(time.Now()) }
	srv := &http.Server{Addr: addr, Handler: hub.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	go func() {
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		lastHealth := -1.0
		lastPromErr := ""
		for {
			if e := col.PrometheusError(); e != lastPromErr {
				if e != "" {
					log.Printf("prometheus: %s (network and disk are silent until it answers)", e)
				} else if lastPromErr != "" {
					log.Printf("prometheus: answering again")
				}
				lastPromErr = e
			}
			if p, err := observe(); err != nil {
				log.Printf("observe: %v", err)
			} else {
				hub.PublishState(p)
				if p.State.Health != lastHealth {
					log.Printf("health %.0f (nodes %d/%d ready, %d pods, %d crash looping, %d pending)",
						p.State.Health, p.Detail.NodesTotal-p.Detail.NodesNotReady, p.Detail.NodesTotal,
						p.Detail.PodsTotal, p.Detail.PodsCrashLooping, p.Detail.PodsPending)
					lastHealth = p.State.Health
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case e := <-col.Events():
				past.Event(e)
				hub.PublishEvent(e)
			}
		}
	}()

	log.Printf("serving on http://%s", addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// printContexts lists kubeconfig contexts without contacting any cluster.
// The desktop app uses it to fill its cluster picker.
func printContexts(kubeconfig string) error {
	rules := clientcmd.NewDefaultClientConfigLoadingRules()
	rules.ExplicitPath = kubeconfig
	raw, err := rules.Load()
	if err != nil {
		return fmt.Errorf("loading kubeconfig: %w", err)
	}
	out := struct {
		Current  string   `json:"current"`
		Contexts []string `json:"contexts"`
	}{Current: raw.CurrentContext, Contexts: []string{}}
	for name := range raw.Contexts {
		out.Contexts = append(out.Contexts, name)
	}
	sort.Strings(out.Contexts)
	return json.NewEncoder(os.Stdout).Encode(out)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func duration(flagVal time.Duration, fileVal string, def time.Duration) (time.Duration, error) {
	if flagVal > 0 {
		return flagVal, nil
	}
	if fileVal != "" {
		return time.ParseDuration(fileVal)
	}
	return def, nil
}

func isLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
