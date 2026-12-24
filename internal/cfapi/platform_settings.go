package cfapi

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// AvailableField reports whether wanted is advertised in available, matching
// dotted and flattened underscore spellings case-insensitively.
func AvailableField(available []string, wanted string) bool {
	wanted = strings.ToLower(strings.TrimSpace(wanted))
	flattened := strings.ReplaceAll(wanted, ".", "_")
	for _, field := range available {
		field = strings.ToLower(strings.TrimSpace(field))
		if field == wanted || field == flattened {
			return true
		}
	}
	return false
}

// ReadAccountDatasetSettings reads and validates account-scoped GraphQL
// dataset settings. When requireWindowLimits is true, positive MaxDuration and
// NotOlderThan limits are also required.
func ReadAccountDatasetSettings(ctx context.Context, api Client, accountID, dataset string, requireWindowLimits bool) (DatasetSettings, error) {
	reader, ok := api.(DatasetSettingsReader)
	if !ok {
		return DatasetSettings{}, errors.New("cloudflare client does not expose dataset settings")
	}
	settings, err := reader.DatasetSettings(ctx, AccountScope, accountID, dataset)
	if err != nil {
		return DatasetSettings{}, fmt.Errorf("read settings for %s: %w", dataset, err)
	}
	if !settings.Enabled {
		return DatasetSettings{}, fmt.Errorf("dataset %s is disabled", dataset)
	}
	if settings.MaxNumberOfFields <= 0 {
		return DatasetSettings{}, fmt.Errorf("dataset %s has an invalid field limit", dataset)
	}
	if settings.MaxPageSize <= 0 {
		return DatasetSettings{}, fmt.Errorf("dataset %s has an invalid page-size limit", dataset)
	}
	if requireWindowLimits && (settings.MaxDuration <= 0 || settings.NotOlderThan <= 0) {
		return DatasetSettings{}, fmt.Errorf("dataset %s is missing its duration or retention limit", dataset)
	}
	return settings, nil
}

// SelectDatasetFields verifies that every required field is advertised and fits
// within settings.MaxNumberOfFields, then appends each available optional
// field while capacity remains.
func SelectDatasetFields(dataset string, settings DatasetSettings, required []string, optional ...string) ([]string, error) {
	for _, field := range required {
		if !AvailableField(settings.AvailableFields, field) {
			return nil, fmt.Errorf("dataset %s is missing required field %s", dataset, field)
		}
	}
	if len(required) > settings.MaxNumberOfFields {
		return nil, fmt.Errorf("dataset %s requires %d fields, limit %d", dataset, len(required), settings.MaxNumberOfFields)
	}
	fields := append([]string(nil), required...)
	for _, field := range optional {
		if field != "" && len(fields) < settings.MaxNumberOfFields && AvailableField(settings.AvailableFields, field) {
			fields = append(fields, field)
		}
	}
	return fields, nil
}

// FieldBudgetChunk pairs one budget-bounded batch of depth field definitions
// with the complete WantedFields slice (fixed dimensions followed by chunk fields).
type FieldBudgetChunk[T any] struct {
	Items  []T
	Fields []string
}

// ChunkBudgetFields filters candidates to those advertised in
// settings.AvailableFields and partitions them into chunks that fit within
// settings.MaxNumberOfFields alongside dims. Returns nil when any dimension is
// unavailable, capacity is nonpositive, or no candidates are available.
func ChunkBudgetFields[T any](settings DatasetSettings, dims []string, candidates []T, fieldName func(T) string) []FieldBudgetChunk[T] {
	for _, dim := range dims {
		if !AvailableField(settings.AvailableFields, dim) {
			return nil
		}
	}
	capacity := settings.MaxNumberOfFields - len(dims)
	if capacity <= 0 {
		return nil
	}
	var available []T
	for _, item := range candidates {
		if AvailableField(settings.AvailableFields, fieldName(item)) {
			available = append(available, item)
		}
	}
	var chunks []FieldBudgetChunk[T]
	for len(available) > 0 {
		n := min(capacity, len(available))
		items := available[:n]
		available = available[n:]
		fields := make([]string, 0, len(dims)+len(items))
		fields = append(fields, dims...)
		for _, item := range items {
			fields = append(fields, fieldName(item))
		}
		chunks = append(chunks, FieldBudgetChunk[T]{Items: items, Fields: fields})
	}
	return chunks
}
