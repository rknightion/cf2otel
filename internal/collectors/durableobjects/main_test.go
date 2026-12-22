package durableobjects

import (
	"fmt"
	"os"
	"testing"

	"github.com/rknightion/cf2otel/internal/cfapi"
	"github.com/rknightion/cf2otel/internal/config"
)

// The loopback fixtures here test collection, not pacing. Without this the
// process-wide limiter keeps its production rates, and once the tests have
// spent its burst every further request sleeps for real. Only the rates are
// raised, so account-based metering still behaves as configured by default.
// internal/cfapi owns the pacing tests.
func TestMain(m *testing.M) {
	limits := config.Default().Cloudflare.RateLimit
	fast := config.BucketConfig{RequestsPerSecond: 10000, Burst: 1000}
	limits.Total, limits.REST, limits.GraphQL, limits.GraphQLScope = fast, fast, fast, fast
	if err := cfapi.ConfigureProcessRateLimit(limits); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}
