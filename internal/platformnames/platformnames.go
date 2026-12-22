// Package platformnames is the shared resource-name policy of the account-level
// platform collectors: resolving IDs to names over paginated REST lists, caching
// them, and bounding how many distinct names a metric can carry. Each collector
// domain holds its own Cache and each collector its own Admission.
package platformnames

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/rknightion/cf2otel/internal/cfapi"
)

// Row is one entry of a resource list. The implementing type's JSON tags say
// which fields of the reply hold the ID and name.
type Row interface {
	Resource() (id, name string)
}

// Cache maps resource IDs to names for one resource list, per account, for an
// hour. A failed refresh replaces the old mapping, so deleted or inaccessible
// names never stay alive indefinitely.
type Cache struct {
	mu      sync.Mutex
	now     func() time.Time // injectable for deterministic TTL evidence
	path    string
	load    func(ctx context.Context, api cfapi.Client, path string) map[string]string
	entries map[string]entry
}

type entry struct {
	until time.Time
	names map[string]string
}

// NewCache returns an empty cache of the list at /accounts/{account}+listPath.
func NewCache[R Row](listPath string) *Cache {
	return &Cache{now: time.Now, path: listPath, load: load[R], entries: map[string]entry{}}
}

// Lookup returns the account's ID to name mapping, or nil if the list could not
// be read completely.
func (c *Cache) Lookup(ctx context.Context, api cfapi.Client, account string) map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if cached, ok := c.entries[account]; ok && now.Before(cached.until) {
		return cached.names
	}
	names := c.load(ctx, api, "/accounts/"+url.PathEscape(account)+c.path)
	c.entries[account] = entry{until: c.now().Add(time.Hour), names: names}
	return names
}

func load[R Row](ctx context.Context, api cfapi.Client, path string) map[string]string {
	getter, ok := api.(cfapi.PageGetter)
	if !ok {
		return nil
	}
	names := map[string]string{}
	ambiguous := map[string]bool{}
	owners := map[string]string{}
	seen := 0
	total := -1
	size := 50
	for page := 1; page <= 100; page++ {
		var envelope struct {
			Result []R `json:"result"`
			Info   struct {
				Page    int `json:"page"`
				PerPage int `json:"per_page"`
				Count   int `json:"count"`
				Total   int `json:"total_count"`
			} `json:"result_info"`
		}
		query := url.Values{"page": {strconv.Itoa(page)}, "per_page": {strconv.Itoa(size)}}
		if err := getter.GetPage(ctx, path, query, &envelope); err != nil {
			return nil
		}
		info := envelope.Info
		if info.Page != page || info.PerPage <= 0 || info.Count != len(envelope.Result) || len(envelope.Result) > info.PerPage || info.Total < 0 || info.Total > 5000 {
			return nil
		}
		if total < 0 {
			total = info.Total
		}
		if total != info.Total {
			return nil
		}
		size = info.PerPage
		seen += len(envelope.Result)
		if seen > 5000 || seen > total {
			return nil
		}
		for _, row := range envelope.Result {
			id, name := row.Resource()
			if id == "" {
				continue
			}
			if strings.TrimSpace(name) == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 128 || name == "other" {
				ambiguous[id] = true
				continue
			}
			if previous, ok := names[id]; ok && previous != name {
				ambiguous[id] = true
			}
			if owner, ok := owners[name]; ok && owner != id {
				ambiguous[id] = true
				ambiguous[owner] = true
			}
			owners[name] = id
			names[id] = name
		}
		if seen == total {
			for id := range ambiguous {
				delete(names, id)
			}
			return names
		}
		if len(envelope.Result) != info.PerPage {
			return nil
		}
	}
	return nil
}

// Sticky admission is per metric and full attribute set for the collector's
// lifetime: 49 normal names plus the reserved other remainder. Missing/invalid
// names and later unadmitted names contribute to the remainder, never disappear.
type Admission struct {
	mu      sync.Mutex
	metrics map[string]map[string]bool
}

// Admit returns name if the metric has room for it, and "other" otherwise.
func (a *Admission) Admit(metric, name string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if name == "" || name == "other" {
		return "other"
	}
	if a.metrics == nil {
		a.metrics = map[string]map[string]bool{}
	}
	if a.metrics[metric] == nil {
		a.metrics[metric] = map[string]bool{}
	}
	admitted := a.metrics[metric]
	if admitted[name] {
		return name
	}
	if len(admitted) >= 49 {
		return "other"
	}
	admitted[name] = true
	return name
}

// Group buckets rows by the resolved name of the resource in the dimension field.
// Rows with no resolved name fall under "other". Gauges keep only the rows of the
// latest complete five-minute bucket in [from, to), and those the collector's
// bucket parser rejects.
func Group(rows []map[string]any, names map[string]string, dimension string, from, to time.Time, gauge bool, rowBucket func(map[string]any) (time.Time, error)) map[string][]map[string]any {
	latest := time.Time{}
	if gauge {
		for _, row := range rows {
			bucket, err := rowBucket(row)
			if err == nil && !bucket.Before(from) && bucket.Before(to) && !bucket.Add(5*time.Minute).After(to) && bucket.After(latest) {
				latest = bucket
			}
		}
	}
	groups := map[string][]map[string]any{}
	for _, row := range rows {
		if gauge {
			bucket, err := rowBucket(row)
			if err == nil && !bucket.Equal(latest) {
				continue
			}
		}
		dims, _ := row["dimensions"].(map[string]any)
		id, _ := dims[dimension].(string)
		name := names[id]
		if name == "" {
			name = "other"
		}
		groups[name] = append(groups[name], row)
	}
	return groups
}
