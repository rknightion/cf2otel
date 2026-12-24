package collector

import (
	"errors"
	"time"
)

// FiveMinuteBucket is the bucket duration used by Cloudflare's five-minute
// GraphQL Groups datasets.
const FiveMinuteBucket = 5 * time.Minute

// FiveMinuteLagAt returns the lag from now to the end of the latest complete
// UTC five-minute bucket at or before now.Add(-lag).
func FiveMinuteLagAt(now time.Time, lag time.Duration) time.Duration {
	return now.Sub(now.UTC().Add(-lag).Truncate(FiveMinuteBucket))
}

// CompleteFiveMinuteWindow aligns [from, to) inward to complete UTC five-minute
// buckets [completeFrom, completeTo) and fails if no complete bucket fits.
func CompleteFiveMinuteWindow(from, to time.Time) (time.Time, time.Time, error) {
	completeFrom := ceilFiveMinute(from)
	completeTo := floorFiveMinute(to)
	if !completeFrom.Before(completeTo) {
		return time.Time{}, time.Time{}, errors.New("window contains no complete five-minute bucket")
	}
	return completeFrom, completeTo, nil
}

// FiveMinuteRowBucket reads dimensions.datetimeFiveMinutes from a GraphQL row as UTC.
func FiveMinuteRowBucket(row map[string]any) (time.Time, error) {
	dimensions, ok := row["dimensions"].(map[string]any)
	if !ok {
		return time.Time{}, errors.New("missing dimensions")
	}
	value, ok := dimensions["datetimeFiveMinutes"]
	if !ok {
		return time.Time{}, errors.New("missing dimensions.datetimeFiveMinutes")
	}
	switch value := value.(type) {
	case time.Time:
		return value.UTC(), nil
	case string:
		parsed, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return time.Time{}, err
		}
		return parsed.UTC(), nil
	default:
		return time.Time{}, errors.New("invalid dimensions.datetimeFiveMinutes type")
	}
}

// AlignedFiveMinuteRowBucket reads dimensions.datetimeFiveMinutes as UTC and
// requires it to sit on an exact five-minute boundary.
func AlignedFiveMinuteRowBucket(row map[string]any) (time.Time, error) {
	bucket, err := FiveMinuteRowBucket(row)
	if err != nil {
		return time.Time{}, err
	}
	if !bucket.Equal(bucket.Truncate(FiveMinuteBucket)) {
		return time.Time{}, errors.New("datetimeFiveMinutes is not aligned to a five-minute bucket")
	}
	return bucket, nil
}

// InFiveMinuteWindow reports whether a five-minute bucket lies wholly inside [from, to).
func InFiveMinuteWindow(bucket, from, to time.Time) bool {
	return !bucket.Before(from) && bucket.Before(to) && !bucket.Add(FiveMinuteBucket).After(to)
}

func floorFiveMinute(value time.Time) time.Time {
	return value.UTC().Truncate(FiveMinuteBucket)
}

func ceilFiveMinute(value time.Time) time.Time {
	utc := value.UTC()
	floor := utc.Truncate(FiveMinuteBucket)
	if floor.Equal(utc) {
		return floor
	}
	return floor.Add(FiveMinuteBucket)
}
