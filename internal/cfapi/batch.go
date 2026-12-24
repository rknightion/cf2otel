package cfapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"time"
)

var _ GraphQLBatchQuerier = (*HTTPClient)(nil)

type preparedBatchSelection struct {
	alias, query          string
	request               GraphQLRequest
	fields, budget, limit int
}

// QueryBatch executes independent selections without joining their sampled rows.
// Entitlement failures, absent aliases and saturated arrays return no results.
func (c *HTTPClient) QueryBatch(ctx context.Context, selections []GraphQLBatchSelection) (map[string]json.RawMessage, error) {
	if len(selections) == 0 {
		return map[string]json.RawMessage{}, nil
	}
	seen := map[string]bool{}
	first := selections[0].Request
	// Validate the entire envelope before any settings or data request.
	for _, s := range selections {
		if !identifier.MatchString(s.Alias) || strings.HasPrefix(s.Alias, "__") || seen[s.Alias] {
			return nil, errors.New("invalid or duplicate GraphQL batch alias")
		}
		seen[s.Alias] = true
		if err := validRequest(s.Request); err != nil {
			return nil, err
		}
		if s.Request.Scope != first.Scope || s.Request.ScopeID != first.ScopeID {
			return nil, errors.New("GraphQL batch requires the same scope and ID")
		}
	}
	var prepared []preparedBatchSelection
	for _, s := range selections {
		r := s.Request
		settings, err := c.settingsFor(ctx, r, false)
		if err != nil {
			return nil, err
		}
		if !settings.Enabled {
			return nil, &UnentitledError{Dataset: r.Dataset, Disabled: true}
		}
		fields := intersect(r.WantedFields, settings.AvailableFields)
		if len(r.WantedFields) == 0 || len(fields) != len(r.WantedFields) {
			return nil, fmt.Errorf("dataset %s batch fields unavailable or duplicated", r.Dataset)
		}
		if settings.MaxNumberOfFields > 0 && len(fields) > settings.MaxNumberOfFields {
			return nil, &FieldLimitError{r.Dataset, len(fields), settings.MaxNumberOfFields}
		}
		if settings.MaxDuration > 0 && r.To.Sub(r.From) > time.Duration(settings.MaxDuration)*time.Second {
			return nil, errors.New("GraphQL batch window exceeds dataset duration")
		}
		if settings.NotOlderThan > 0 {
			cutoff := time.Now().Add(-time.Duration(settings.NotOlderThan) * time.Second)
			if r.From.Before(cutoff) {
				return nil, &RetentionGapError{Dataset: r.Dataset, Floor: cutoff}
			}
		}
		limit := r.Limit
		if limit <= 0 {
			limit = 100
		}
		if settings.MaxPageSize > 0 && limit > settings.MaxPageSize {
			limit = settings.MaxPageSize
		}
		filter := map[string]any{}
		for k, v := range r.Filter {
			filter[k] = v
		}
		filter["datetime_geq"] = r.From.UTC().Format(time.RFC3339)
		filter["datetime_lt"] = r.To.UTC().Format(time.RFC3339)
		f, err := gqlValue(filter)
		if err != nil {
			return nil, err
		}
		query := fmt.Sprintf("%s:%s(limit:%d,filter:%s){%s}", s.Alias, r.Dataset, limit, f, selection(fields))
		prepared = append(prepared, preparedBatchSelection{s.Alias, query, r, len(fields), settings.MaxNumberOfFields, limit})
	}
	result := map[string]json.RawMessage{}
	for start := 0; start < len(prepared); {
		end, total, budget := start, 0, 0
		for end < len(prepared) {
			p := prepared[end]
			nextBudget := budget
			if p.budget > 0 && (nextBudget == 0 || p.budget < nextBudget) {
				nextBudget = p.budget
			}
			if end > start && nextBudget > 0 && total+p.fields > nextBudget {
				break
			}
			budget = nextBudget
			total += p.fields
			end++
		}
		queries := make([]string, 0, end-start)
		for _, p := range prepared[start:end] {
			queries = append(queries, p.query)
		}
		q := fmt.Sprintf("{viewer{%s(%s){%s}}}", scopeName(first.Scope), scopeFilter(first.Scope, first.ScopeID), strings.Join(queries, " "))
		response, err := c.graph(ctx, first.Scope, first.ScopeID, q)
		if err != nil {
			return nil, err
		}
		if err = gqlErrors(response); err != nil {
			return nil, err
		}
		node, err := firstNode(response, first.Scope)
		if err != nil {
			return nil, err
		}
		for _, p := range prepared[start:end] {
			raw, ok := node[p.alias]
			if !ok || len(raw) == 0 || raw[0] != '[' {
				return nil, errors.New("GraphQL batch response missing row array")
			}
			var rows []json.RawMessage
			if err = json.Unmarshal(raw, &rows); err != nil {
				return nil, err
			}
			if len(rows) >= p.limit {
				return nil, &SaturationError{Dataset: p.request.Dataset, From: p.request.From, To: p.request.To, Limit: p.limit}
			}
			result[p.alias] = raw
		}
		start = end
	}
	return result, nil
}

// QueryDepthLeaf reads one platform depth selection, preserving numeric
// lexemes and requiring a nonnull row array.
func QueryDepthLeaf(ctx context.Context, api Client, request GraphQLRequest) ([]map[string]any, error) {
	batch, ok := api.(GraphQLBatchQuerier)
	if !ok {
		return nil, errors.New("depth collection requires raw GraphQL batch queries")
	}
	const alias = "depth"
	result, err := batch.QueryBatch(ctx, []GraphQLBatchSelection{{Alias: alias, Request: request}})
	if err != nil {
		return nil, err
	}
	raw := bytes.TrimSpace(result[alias])
	if len(raw) == 0 || raw[0] != '[' {
		return nil, errors.New("depth dataset must be a nonnull row array")
	}
	var rows []map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// DepthCount reads a required additive count from a platform depth row. It
// validates the exact value as an unsigned 64-bit integer before rounding to
// the float counter representation.
func DepthCount(row map[string]any, field string) (float64, error) {
	part, key, _ := strings.Cut(field, ".")
	group, _ := row[part].(map[string]any)
	n, ok := group[key].(json.Number)
	if !ok {
		return 0, fmt.Errorf("missing or invalid selected count %s", field)
	}
	integer, ok := new(big.Rat).SetString(n.String())
	if !ok || !integer.IsInt() || !integer.Num().IsUint64() {
		return 0, fmt.Errorf("invalid unsigned integral count %s", field)
	}
	return n.Float64()
}

// DepthNumber reads an optional finite nonnegative statistic from a platform
// depth row. Missing/null values and finite negative sentinel values return
// (0, false, nil); malformed or non-finite values fail.
func DepthNumber(row map[string]any, field string) (float64, bool, error) {
	part, key, ok := strings.Cut(field, ".")
	var raw any
	if !ok {
		raw = row[field]
	} else {
		group, _ := row[part].(map[string]any)
		raw = group[key]
	}
	if n, ok := raw.(json.Number); ok {
		value, err := n.Float64()
		if err != nil {
			return 0, false, fmt.Errorf("invalid optional depth field %s: %w", field, err)
		}
		raw = value
	}
	if raw == nil {
		return 0, false, nil
	}
	if n, ok := PlatformNumber(raw); ok {
		return n, true, nil
	}
	if n, ok := raw.(float64); ok && n < 0 && !math.IsInf(n, 0) {
		return 0, false, nil
	}
	return 0, false, fmt.Errorf("invalid optional depth field %s", field)
}
