package config

import (
	"strings"
	"testing"
)

func plainOTLPConfig() Config {
	c := Default()
	c.Cloudflare.APIToken = "test-token"
	c.Cloudflare.AccountID = "test-account"
	c.OTLP.Endpoint = "http://collector.example:4318"
	return c
}

func TestValidateAllowsPlainOTLPEndpointWithoutCredentials(t *testing.T) {
	for _, endpoint := range []string{"http://collector.example:4318", "https://collector.example:4318"} {
		c := plainOTLPConfig()
		c.OTLP.Endpoint = endpoint
		if err := c.Validate(); err != nil {
			t.Fatalf("%s: %v", endpoint, err)
		}
	}
}

func TestValidateRejectsHalfConfiguredGrafanaCloudCredentials(t *testing.T) {
	c := plainOTLPConfig()
	c.OTLP.Endpoint = "https://example.com/otlp"
	c.OTLP.GrafanaCloud.InstanceID = "1"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "set together") {
		t.Fatalf("instance without token: %v", err)
	}
	c.OTLP.GrafanaCloud.InstanceID = ""
	c.OTLP.GrafanaCloud.Token = "secret"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "set together") {
		t.Fatalf("token without instance: %v", err)
	}
}
