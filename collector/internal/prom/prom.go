// Package prom reads a few numbers from a Prometheus server.
//
// Thrum uses Prometheus for what the Kubernetes API cannot tell it: how
// much network and disk activity there is. It only runs instant queries,
// so it needs nothing beyond read access to the query API.
package prom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Default queries assume node_exporter, which nearly every Prometheus
// installation on Kubernetes scrapes. All of them can be replaced in config.
const (
	// Bytes per second in and out of real network interfaces.
	DefaultNetworkQuery = `sum(rate(node_network_receive_bytes_total{device!~"lo|veth.*|docker.*|cni.*|flannel.*|cali.*|cilium.*|br-.*"}[2m])) + sum(rate(node_network_transmit_bytes_total{device!~"lo|veth.*|docker.*|cni.*|flannel.*|cali.*|cilium.*|br-.*"}[2m]))`
	// Bytes per second read from and written to disks.
	DefaultDiskQuery = `sum(rate(node_disk_read_bytes_total[2m])) + sum(rate(node_disk_written_bytes_total[2m]))`
	// Fraction of CPU in use, 0..1. Used only when metrics-server is absent.
	DefaultCPUQuery = `1 - avg(rate(node_cpu_seconds_total{mode="idle"}[2m]))`
	// Fraction of memory in use, 0..1. Used only when metrics-server is absent.
	DefaultMemoryQuery = `1 - sum(node_memory_MemAvailable_bytes) / sum(node_memory_MemTotal_bytes)`
)

// Config is the "prometheus" section of the collector's config file.
type Config struct {
	// URL of the Prometheus server, for example http://localhost:9090.
	// Empty disables Prometheus.
	URL string `json:"url"`
	// BearerTokenFile optionally holds a token sent with every query.
	BearerTokenFile string `json:"bearerTokenFile"`

	NetworkQuery string `json:"networkQuery"`
	DiskQuery    string `json:"diskQuery"`
	CPUQuery     string `json:"cpuQuery"`
	MemoryQuery  string `json:"memoryQuery"`

	// The throughput that counts as "fully busy". Zero means learn it
	// from the busiest level seen so far.
	NetworkFullBytesPerSecond float64 `json:"networkFullBytesPerSecond"`
	DiskFullBytesPerSecond    float64 `json:"diskFullBytesPerSecond"`
}

// WithDefaults fills in the built-in queries.
func (c Config) WithDefaults() Config {
	if c.NetworkQuery == "" {
		c.NetworkQuery = DefaultNetworkQuery
	}
	if c.DiskQuery == "" {
		c.DiskQuery = DefaultDiskQuery
	}
	if c.CPUQuery == "" {
		c.CPUQuery = DefaultCPUQuery
	}
	if c.MemoryQuery == "" {
		c.MemoryQuery = DefaultMemoryQuery
	}
	return c
}

// ErrNoData means the query ran but matched no series, for example
// because node_exporter is not installed.
var ErrNoData = errors.New("query returned no data")

// Client runs instant queries.
type Client struct {
	base  *url.URL
	token string
	http  *http.Client
}

// NewClient validates the address and reads the token file if one is set.
func NewClient(cfg Config) (*Client, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("prometheus url %q must be an http or https address", cfg.URL)
	}
	c := &Client{base: u, http: &http.Client{Timeout: 8 * time.Second}}
	if cfg.BearerTokenFile != "" {
		raw, err := os.ReadFile(cfg.BearerTokenFile)
		if err != nil {
			return nil, fmt.Errorf("prometheus token: %w", err)
		}
		c.token = strings.TrimSpace(string(raw))
	}
	return c, nil
}

type queryResponse struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		ResultType string          `json:"resultType"`
		Result     json.RawMessage `json:"result"`
	} `json:"data"`
}

// Query runs an instant query that should produce a single number.
func (c *Client) Query(ctx context.Context, query string) (float64, error) {
	u := c.base.JoinPath("api/v1/query")
	u.RawQuery = url.Values{"query": {query}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return 0, err
	}
	var qr queryResponse
	if err := json.Unmarshal(body, &qr); err != nil {
		return 0, fmt.Errorf("prometheus answered %s with something that is not JSON", res.Status)
	}
	if qr.Status != "success" {
		return 0, fmt.Errorf("prometheus: %s", firstNonEmpty(qr.Error, res.Status))
	}

	// A sample is [timestamp, "value"].
	parse := func(sample []any) (float64, error) {
		if len(sample) != 2 {
			return 0, errors.New("prometheus: malformed sample")
		}
		s, ok := sample[1].(string)
		if !ok {
			return 0, errors.New("prometheus: malformed sample value")
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, ErrNoData
		}
		return v, nil
	}
	switch qr.Data.ResultType {
	case "scalar":
		var sample []any
		if err := json.Unmarshal(qr.Data.Result, &sample); err != nil {
			return 0, err
		}
		return parse(sample)
	case "vector":
		var series []struct {
			Value []any `json:"value"`
		}
		if err := json.Unmarshal(qr.Data.Result, &series); err != nil {
			return 0, err
		}
		if len(series) == 0 {
			return 0, ErrNoData
		}
		if len(series) > 1 {
			return 0, fmt.Errorf("query returned %d series, want one number (wrap it in sum() or avg())", len(series))
		}
		return parse(series[0].Value)
	default:
		return 0, fmt.Errorf("query returned a %s, want a single number", qr.Data.ResultType)
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// Scaler turns a throughput in bytes per second into a 0..1 activity level.
//
// Clusters differ by orders of magnitude, so unless a fixed "full" level
// is configured, the scaler measures against the busiest level it has
// seen. That peak fades slowly, so one burst does not flatten everything
// after it forever. A floor keeps an idle cluster from sounding busy just
// because its tiny trickle is the most it has ever done.
type Scaler struct {
	// Full, when positive, is the fixed throughput that maps to 1.
	Full float64
	// Floor is the smallest value the learned peak may take.
	Floor float64
	// HalfLife is how long the learned peak takes to fade by half.
	HalfLife time.Duration

	peak float64
	last time.Time
}

// NewScaler returns a scaler with a 1 MiB/s floor and a one hour half-life.
func NewScaler(full float64) *Scaler {
	return &Scaler{Full: full, Floor: 1 << 20, HalfLife: time.Hour}
}

// Scale reports where v sits between idle and fully busy.
func (s *Scaler) Scale(v float64, now time.Time) float64 {
	if math.IsNaN(v) || v <= 0 {
		v = 0
	}
	ref := s.Full
	if ref <= 0 {
		if !s.last.IsZero() && s.HalfLife > 0 {
			s.peak *= math.Pow(0.5, now.Sub(s.last).Seconds()/s.HalfLife.Seconds())
		}
		s.last = now
		if v > s.peak {
			s.peak = v
		}
		ref = math.Max(s.peak, s.Floor)
	}
	// A square root spreads out the low end, where most of the time is
	// spent, instead of leaving the sound flat until a burst arrives.
	return math.Min(1, math.Sqrt(v/ref))
}
