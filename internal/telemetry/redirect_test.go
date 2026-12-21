package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	otellog "go.opentelemetry.io/otel/log"

	"github.com/rknightion/cf2otel/internal/semconv"
)

// The configured OTLP/HTTP endpoint is the only destination: a redirect
// response is an export failure, not a new target.
func TestOTLPHTTPExportDoesNotFollowRedirects(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "localhost"} {
		t.Run(host, func(t *testing.T) {
			var mu sync.Mutex
			sent := map[string]bool{}
			var followed []string
			other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				followed = append(followed, r.URL.Path)
			}))
			defer other.Close()
			target := strings.Replace(other.URL, "127.0.0.1", host, 1)
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				sent[r.URL.Path] = true
				mu.Unlock()
				http.Redirect(w, r, target+r.URL.Path, http.StatusTemporaryRedirect)
			}))
			defer srv.Close()
			ca := filepath.Join(t.TempDir(), "ca.pem")
			writePEM(t, ca, "CERTIFICATE", srv.Certificate().Raw)
			t.Setenv("OTEL_EXPORTER_OTLP_CERTIFICATE", ca)

			p, err := NewProviders(context.Background(), ProviderOptions{Endpoint: srv.URL, Headers: map[string]string{"X-Fixture": "value"}, Interval: time.Hour})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			seq := p.BeginCommit()
			if err := p.Emitter.Counter(ctx, semconv.MetricScrapeSuccess, 1); err != nil {
				t.Fatal(err)
			}
			if err := p.Emitter.LogEvent(ctx, semconv.EventWindowGap, "probe", time.Now(), otellog.SeverityInfo); err != nil {
				t.Fatal(err)
			}
			if err := p.Emitter.Span(ctx, SpanSpec{Name: semconv.SpanAPIRequest, Start: time.Now().Add(-time.Second), End: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if err := p.FlushCommit(ctx, seq); err == nil {
				t.Error("redirected export reported success")
			}
			_ = p.Shutdown(ctx)

			mu.Lock()
			defer mu.Unlock()
			for _, path := range []string{"/v1/metrics", "/v1/logs", "/v1/traces"} {
				if !sent[path] {
					t.Errorf("configured endpoint received no request for %s", path)
				}
			}
			if len(followed) != 0 {
				t.Errorf("redirect target received requests for %v", followed)
			}
		})
	}
}
