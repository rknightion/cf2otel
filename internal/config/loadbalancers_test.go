package config

import (
	"strings"
	"testing"
)

func TestLoadBalancersOriginNamesDefaultOffAndValidated(t *testing.T) {
	d := Default()
	if d.LoadBalancers.OriginNames || d.LoadBalancers.MaxOriginSeries != 100 {
		t.Fatalf("origin names must default off with a cap of 100: %+v", d.LoadBalancers)
	}
	for _, n := range []int{0, -1, 5001} {
		c := Default()
		c.LoadBalancers.MaxOriginSeries = n
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "loadbalancers.max_origin_series") {
			t.Fatalf("cap %d accepted: %v", n, err)
		}
	}
	c := Default()
	c.LoadBalancers = LoadBalancersConfig{OriginNames: true, MaxOriginSeries: 5000}
	if err := c.Validate(); err != nil && strings.Contains(err.Error(), "loadbalancers.") {
		t.Fatal(err)
	}
}
