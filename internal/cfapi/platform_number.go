package cfapi

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// PlatformNumericField reads a finite nonnegative D1 or KV metric from a row.
// A dotted field splits at the first dot. Narrow integers are not accepted here.
func PlatformNumericField(row map[string]any, field string) (float64, bool) {
	parts := strings.SplitN(field, ".", 2)
	var value any
	if len(parts) == 1 {
		value = row[field]
	} else {
		group, ok := row[parts[0]].(map[string]any)
		if !ok {
			return 0, false
		}
		value = group[parts[1]]
	}
	if value == nil {
		return 0, false
	}
	var number float64
	switch value := value.(type) {
	case float64:
		number = value
	case float32:
		number = float64(value)
	case int:
		number = float64(value)
	case int32:
		number = float64(value)
	case int64:
		number = float64(value)
	case uint:
		number = float64(value)
	case uint32:
		number = float64(value)
	case uint64:
		number = float64(value)
	case json.Number:
		parsed, err := value.Float64()
		if err != nil {
			return 0, false
		}
		number = parsed
	case string:
		parsed, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return 0, false
		}
		number = parsed
	default:
		return 0, false
	}
	return number, number >= 0 && !math.IsNaN(number) && !math.IsInf(number, 0)
}

// PlatformNumber reads a finite nonnegative Durable Objects or Queues metric.
// The scalar reader also accepts int8, int16, uint8 and uint16 values.
func PlatformNumber(value any) (float64, bool) {
	var number float64
	switch value := value.(type) {
	case float64:
		number = value
	case float32:
		number = float64(value)
	case int:
		number = float64(value)
	case int8:
		number = float64(value)
	case int16:
		number = float64(value)
	case int32:
		number = float64(value)
	case int64:
		number = float64(value)
	case uint:
		number = float64(value)
	case uint8:
		number = float64(value)
	case uint16:
		number = float64(value)
	case uint32:
		number = float64(value)
	case uint64:
		number = float64(value)
	case json.Number:
		parsed, err := value.Float64()
		if err != nil {
			return 0, false
		}
		number = parsed
	case string:
		parsed, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return 0, false
		}
		number = parsed
	default:
		return 0, false
	}
	return number, number >= 0 && !math.IsNaN(number) && !math.IsInf(number, 0)
}
