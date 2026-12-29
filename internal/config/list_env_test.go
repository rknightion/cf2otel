package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Every list setting the environment-variable reference documents must accept
// a comma-separated value, not load it as one element.
func TestListEnvironmentVariablesSplitOnCommas(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CF2OTEL_CLOUDFLARE__API_TOKEN", "test-token")
	t.Setenv("CF2OTEL_OTLP__GRAFANA_CLOUD__TOKEN", "test-otel-token")
	for _, tc := range []struct {
		env, value string
		got        func(*Config) []string
		want       []string
	}{
		{"CF2OTEL_CLOUDFLARE__ZONES", "zone-a,zone-b", func(c *Config) []string { return c.Cloudflare.Zones }, []string{"zone-a", "zone-b"}},
		{"CF2OTEL_HTTP__HOSTS", "a.example.com,b.example.com", func(c *Config) []string { return c.HTTP.Hosts }, []string{"a.example.com", "b.example.com"}},
		{"CF2OTEL_HTTP__ZONES", "zone-a,zone-b", func(c *Config) []string { return c.HTTP.Zones }, []string{"zone-a", "zone-b"}},
		{"CF2OTEL_AI_GATEWAY__GATEWAYS", "gw-a,gw-b", func(c *Config) []string { return c.AIGateway.Gateways }, []string{"gw-a", "gw-b"}},
		{"CF2OTEL_HTTP__BREAKDOWNS", " country, , method,", func(c *Config) []string { return c.HTTP.Breakdowns }, []string{"country", "method"}},
		{"CF2OTEL_ZONES__EXCLUDE", "zone-a, zone-b ", func(c *Config) []string { return c.Zones.Exclude }, []string{"zone-a", "zone-b"}},
	} {
		t.Run(tc.env, func(t *testing.T) {
			t.Setenv(tc.env, tc.value)
			c, err := Load(path)
			if err != nil {
				t.Fatalf("load: %v", err)
			}
			if got := tc.got(c); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("%s=%q loaded %q, want %q", tc.env, tc.value, got, tc.want)
			}
		})
	}
}
