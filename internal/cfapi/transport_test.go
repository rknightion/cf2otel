package cfapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/cf2otel/internal/config"
)

// The production ping timeouts apply in full: the whole exchange, TLS and
// HTTP/2 included, runs over in-memory pipes on the synctest clock.
func TestClientReplacesHTTP2ConnectionSilencedByOutage(t *testing.T) {
	virtualDefaultBudgetProcess(t, func(t *testing.T) {
		var http2 atomic.Bool
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http2.Store(r.ProtoMajor == 2)
			_, _ = w.Write([]byte(`{"success":true,"result":{}}`))
		})
		// Only for its certificate and a client configured to trust it.
		fixture := httptest.NewTestServer(t, handler)
		fixture.EnableHTTP2 = true
		transport := fixture.Client().Transport.(*http.Transport).Clone()
		proxy := newBlackholeProxy(t)
		server := &http.Server{Handler: handler, TLSConfig: fixture.TLS.Clone()}
		go func() { _ = server.ServeTLS(proxy, "", "") }()
		defer func() { _ = server.Close() }()
		transport.DialTLSContext = nil
		transport.DialContext = proxy.Dial
		http.DefaultTransport = transport
		c := New(config.CloudflareConfig{APIBase: "https://example.com", APIToken: "test", Timeout: time.Second})
		get := func() error {
			var out struct{}
			return c.Get(context.Background(), "/zones", nil, &out)
		}
		if err := get(); err != nil {
			t.Fatal(err)
		}
		if !http2.Load() {
			t.Fatal("fixture did not negotiate HTTP/2")
		}
		proxy.Outage()
		if err := get(); err == nil {
			t.Fatal("request succeeded during the outage")
		}
		proxy.Restore()
		deadline := time.Now().Add(30 * time.Second)
		for err := get(); err != nil; err = get() {
			if time.Now().After(deadline) {
				t.Fatalf("client still failing 30s after the network returned: %v", err)
			}
		}
	})
}
