package cfapi

import (
	"encoding/json"
	"math"
	"strconv"
)

// IntegralCount reads a nonnegative, finite whole count from a decoded GraphQL value.
// It validates the resulting float64, not the exact source value as DepthCount does.
func IntegralCount(value any) (float64, bool) {
	var count float64
	switch n := value.(type) {
	case float64:
		count = n
	case float32:
		count = float64(n)
	case int:
		count = float64(n)
	case int32:
		count = float64(n)
	case int64:
		count = float64(n)
	case uint:
		count = float64(n)
	case uint32:
		count = float64(n)
	case uint64:
		count = float64(n)
	case json.Number:
		parsed, err := n.Float64()
		if err != nil {
			return 0, false
		}
		count = parsed
	case string:
		parsed, err := strconv.ParseFloat(n, 64)
		if err != nil {
			return 0, false
		}
		count = parsed
	default:
		return 0, false
	}
	return count, count >= 0 && !math.IsNaN(count) && !math.IsInf(count, 0) && math.Trunc(count) == count
}
