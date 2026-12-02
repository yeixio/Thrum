package prom

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func server(t *testing.T, answers map[string]string) (*httptest.Server, *[]string) {
	t.Helper()
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		if r.URL.Path != "/prom/api/v1/query" {
			http.NotFound(w, r)
			return
		}
		body, ok := answers[r.URL.Query().Get("query")]
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			body = `{"status":"error","error":"parse error"}`
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &auth
}

func TestQuery(t *testing.T) {
	srv, _ := server(t, map[string]string{
		"one":    `{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1700000000,"1234.5"]}]}}`,
		"scalar": `{"status":"success","data":{"resultType":"scalar","result":[1700000000,"0.42"]}}`,
		"none":   `{"status":"success","data":{"resultType":"vector","result":[]}}`,
		"nan":    `{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1,"NaN"]}]}}`,
		"many":   `{"status":"success","data":{"resultType":"vector","result":[{"value":[1,"1"]},{"value":[1,"2"]}]}}`,
		"matrix": `{"status":"success","data":{"resultType":"matrix","result":[]}}`,
	})
	// A path prefix must be preserved, as with Prometheus behind a proxy.
	c, err := NewClient(Config{URL: srv.URL + "/prom"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if v, err := c.Query(ctx, "one"); err != nil || v != 1234.5 {
		t.Errorf("vector: %v %v", v, err)
	}
	if v, err := c.Query(ctx, "scalar"); err != nil || v != 0.42 {
		t.Errorf("scalar: %v %v", v, err)
	}
	for _, q := range []string{"none", "nan"} {
		if _, err := c.Query(ctx, q); !errors.Is(err, ErrNoData) {
			t.Errorf("%s: err = %v, want ErrNoData", q, err)
		}
	}
	if _, err := c.Query(ctx, "many"); err == nil || !strings.Contains(err.Error(), "2 series") {
		t.Errorf("many: %v", err)
	}
	if _, err := c.Query(ctx, "matrix"); err == nil {
		t.Error("matrix should be rejected")
	}
	if _, err := c.Query(ctx, "bad query"); err == nil || !strings.Contains(err.Error(), "parse error") {
		t.Errorf("error response: %v", err)
	}
}

func TestBearerTokenAndURLValidation(t *testing.T) {
	srv, auth := server(t, map[string]string{
		"one": `{"status":"success","data":{"resultType":"scalar","result":[1,"1"]}}`,
	})
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("abc123\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := NewClient(Config{URL: srv.URL + "/prom", BearerTokenFile: tokenFile})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Query(context.Background(), "one"); err != nil {
		t.Fatal(err)
	}
	if got := (*auth)[0]; got != "Bearer abc123" {
		t.Errorf("Authorization = %q", got)
	}
	for _, bad := range []string{"", "localhost:9090", "ftp://x", "http://"} {
		if _, err := NewClient(Config{URL: bad}); err == nil {
			t.Errorf("url %q should be rejected", bad)
		}
	}
	if _, err := NewClient(Config{URL: srv.URL, BearerTokenFile: "/does/not/exist"}); err == nil {
		t.Error("missing token file should be an error")
	}
}

func TestScalerWithFixedFullLevel(t *testing.T) {
	s := NewScaler(100)
	now := time.Now()
	for in, want := range map[float64]float64{0: 0, -5: 0, 25: 0.5, 100: 1, 400: 1} {
		if got := s.Scale(in, now); got != want {
			t.Errorf("Scale(%v) = %v, want %v", in, got, want)
		}
	}
}

func TestScalerLearnsThePeak(t *testing.T) {
	s := NewScaler(0)
	now := time.Now()
	const MiB = 1 << 20

	// A trickle on an idle cluster stays quiet because of the floor.
	if got := s.Scale(0.01*MiB, now); got > 0.11 {
		t.Errorf("idle trickle = %v, want about 0.1", got)
	}
	// The busiest level seen becomes "full".
	if got := s.Scale(400*MiB, now); got != 1 {
		t.Errorf("new peak = %v, want 1", got)
	}
	if got := s.Scale(100*MiB, now); got != 0.5 {
		t.Errorf("quarter of peak = %v, want 0.5", got)
	}
	// The peak fades, so the same traffic reads as busier a day later.
	later := s.Scale(100*MiB, now.Add(24*time.Hour))
	if later != 1 {
		t.Errorf("after the peak faded = %v, want 1", later)
	}
	// And it never fades below the floor.
	if got := s.Scale(0.25*MiB, now.Add(1000*time.Hour)); got != 0.5 {
		t.Errorf("at the floor = %v, want 0.5", got)
	}
}
