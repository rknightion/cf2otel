package kv

import (
	"github.com/rknightion/cf2otel/internal/collector"
	"github.com/rknightion/cf2otel/internal/platformnames"
)

const resourceDimension = "namespaceId"

type resourceRow struct {
	ID   string `json:"id"`
	Name string `json:"title"`
}

func (r resourceRow) Resource() (string, string) { return r.ID, r.Name }

// One cache is shared by the collectors registered in this domain.
func newNameCache() *platformnames.Cache {
	return platformnames.NewCache[resourceRow]("/storage/kv/namespaces")
}

// Register installs the enabled account-level KV Groups window collectors.
func Register(deps collector.Deps) {
	names := newNameCache()
	for _, spec := range datasets {
		cfg := deps.Config.Collector(spec.collector)
		if cfg.Enabled {
			c := newGroupsCollector(deps.Config, deps.API, spec)
			c.names = names
			deps.Registry.RegisterWindow(c, cfg.Interval, cfg.InitialLookback, cfg.MaxWindow)
		}
	}
}
