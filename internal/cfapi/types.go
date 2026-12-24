// Package cfapi is the only package permitted to call Cloudflare. It supports read requests only.
package cfapi

import (
	"context"
	"encoding/json"
	"net/url"
	"time"
)

type Scope string

const (
	AccountScope Scope = "account"
	ZoneScope    Scope = "zone"
)

type GraphQLRequest struct {
	Scope        Scope
	ScopeID      string
	Dataset      string
	WantedFields []string
	// JoinFields are selected in every field chunk and uniquely identify a row
	// within one query window. A wide query without them must fail closed.
	JoinFields []string
	Filter     map[string]any
	From, To   time.Time
	Limit      int
}

// GraphQLBatchSelection names an independent selection in a same-scope batch.
// Aliases must be unique GraphQL identifiers. Request uses the ordinary query
// field and filter syntax; selections are never joined or summed together.
type GraphQLBatchSelection struct {
	Alias   string
	Request GraphQLRequest
}

// GraphQLBatchQuerier is optional: Client and Query retain their existing
// contract. QueryBatch returns JSON row arrays keyed by alias, or no results on
// failure. Compatible selections share a POST unless the combined field budget
// requires multiple batches. Windows exceeding entitlement limits fail closed.
type GraphQLBatchQuerier interface {
	QueryBatch(context.Context, []GraphQLBatchSelection) (map[string]json.RawMessage, error)
}

// DatasetSettingsReader reads Cloudflare GraphQL entitlement and limit metadata.
type DatasetSettingsReader interface {
	DatasetSettings(ctx context.Context, scope Scope, scopeID, dataset string) (DatasetSettings, error)
}

type DatasetSettings struct {
	Enabled           bool     `json:"enabled"`
	AvailableFields   []string `json:"availableFields"`
	MaxNumberOfFields int      `json:"maxNumberOfFields"`
	MaxDuration       int64    `json:"maxDuration"`
	NotOlderThan      int64    `json:"notOlderThan"`
	MaxPageSize       int      `json:"maxPageSize"`
}
type Account struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Zone struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Account struct {
		ID string `json:"id"`
	} `json:"account"`
}
type Gateway struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type Client interface {
	Get(ctx context.Context, path string, query url.Values, out any) error
	Query(ctx context.Context, request GraphQLRequest, out any) error
	Zones(ctx context.Context) ([]Zone, error)
}

// RawGetter reads JSON endpoints that do not use Cloudflare's result envelope,
// such as AI Gateway request and response bodies.
type RawGetter interface {
	GetRaw(ctx context.Context, path string, query url.Values, out any) error
}

// PageGetter preserves result_info alongside result for collectors that must
// follow server-capped REST pages. Get unwraps result and cannot supply it.
type PageGetter interface {
	GetPage(ctx context.Context, path string, query url.Values, out any) error
}
type Page struct {
	Result     json.RawMessage `json:"result"`
	ResultInfo struct {
		Page       int    `json:"page"`
		PerPage    int    `json:"per_page"`
		TotalCount int    `json:"total_count"`
		Cursor     string `json:"cursor"`
	} `json:"result_info"`
}
