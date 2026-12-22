package d1

import (
	"github.com/rknightion/cf2otel/internal/collector"
	"github.com/rknightion/cf2otel/internal/platformnames"
)

const resourceDimension = "databaseId"

type resourceRow struct {
	ID   string `json:"uuid"`
	Name string `json:"name"`
}

func (r resourceRow) Resource() (string, string) { return r.ID, r.Name }

// One cache is shared by the collectors registered in this domain.
func newNameCache() *platformnames.Cache {
	return platformnames.NewCache[resourceRow]("/d1/database")
}

// Register installs the enabled account-level D1 Groups window collectors.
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
