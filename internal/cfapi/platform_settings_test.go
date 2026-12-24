package cfapi

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"slices"
	"testing"
)

type settingsFakeClient struct {
	settings DatasetSettings
	err      error
}

func (f settingsFakeClient) Get(context.Context, string, url.Values, any) error {
	return errors.New("unexpected Get")
}

func (f settingsFakeClient) Query(context.Context, GraphQLRequest, any) error {
	return errors.New("unexpected Query")
}

func (f settingsFakeClient) Zones(context.Context) ([]Zone, error) {
	return nil, errors.New("unexpected Zones")
}

func (f settingsFakeClient) DatasetSettings(_ context.Context, scope Scope, scopeID, dataset string) (DatasetSettings, error) {
	if scope != AccountScope || scopeID != "account-fixture" || dataset != "fixtureDataset" {
		return DatasetSettings{}, errors.New("unexpected settings lookup")
	}
	return f.settings, f.err
}

type noSettingsClient struct{}

func (noSettingsClient) Get(context.Context, string, url.Values, any) error { return nil }
func (noSettingsClient) Query(context.Context, GraphQLRequest, any) error   { return nil }
func (noSettingsClient) Zones(context.Context) ([]Zone, error)              { return nil, nil }

func TestAvailableField(t *testing.T) {
	available := []string{"count", " dimensions_datetimeFiveMinutes ", "sum_readQueries"}
	for _, tc := range []struct {
		wanted string
		want   bool
	}{
		{"count", true},
		{"dimensions.datetimeFiveMinutes", true},
		{"DIMENSIONS.DATETIMEFIVEMINUTES", true},
		{"sum.readQueries", true},
		{"sum.writeQueries", false},
	} {
		if got := AvailableField(available, tc.wanted); got != tc.want {
			t.Errorf("AvailableField(%q) = %v, want %v", tc.wanted, got, tc.want)
		}
	}
}

func TestReadAccountDatasetSettingsValidation(t *testing.T) {
	valid := DatasetSettings{
		Enabled:           true,
		AvailableFields:   []string{"count"},
		MaxNumberOfFields: 4,
		MaxPageSize:       100,
		MaxDuration:       300,
		NotOlderThan:      3600,
	}
	if _, err := ReadAccountDatasetSettings(context.Background(), noSettingsClient{}, "account-fixture", "fixtureDataset", false); err == nil {
		t.Fatal("expected error when client lacks DatasetSettingsReader")
	}
	got, err := ReadAccountDatasetSettings(context.Background(), settingsFakeClient{settings: valid}, "account-fixture", "fixtureDataset", true)
	if err != nil || got.MaxPageSize != 100 {
		t.Fatalf("valid settings failed: %+v, %v", got, err)
	}

	withoutWindow := valid
	withoutWindow.MaxDuration = 0
	if _, err := ReadAccountDatasetSettings(context.Background(), settingsFakeClient{settings: withoutWindow}, "account-fixture", "fixtureDataset", false); err != nil {
		t.Fatalf("optional window limits unexpectedly rejected: %v", err)
	}
	if _, err := ReadAccountDatasetSettings(context.Background(), settingsFakeClient{settings: withoutWindow}, "account-fixture", "fixtureDataset", true); err == nil {
		t.Fatal("expected error when requireWindowLimits=true and MaxDuration=0")
	}

	for name, mutate := range map[string]func(*DatasetSettings){
		"disabled":        func(s *DatasetSettings) { s.Enabled = false },
		"zero-fields":     func(s *DatasetSettings) { s.MaxNumberOfFields = 0 },
		"zero-page":       func(s *DatasetSettings) { s.MaxPageSize = 0 },
		"zero-retention":  func(s *DatasetSettings) { s.NotOlderThan = 0 },
		"upstream-failed": func(s *DatasetSettings) {},
	} {
		t.Run(name, func(t *testing.T) {
			s := valid
			mutate(&s)
			var readErr error
			if name == "upstream-failed" {
				readErr = errors.New("boom")
			}
			if _, err := ReadAccountDatasetSettings(context.Background(), settingsFakeClient{settings: s, err: readErr}, "account-fixture", "fixtureDataset", true); err == nil {
				t.Fatalf("expected error for %s", name)
			}
		})
	}
}

func TestSelectDatasetFields(t *testing.T) {
	settings := DatasetSettings{
		Enabled:           true,
		AvailableFields:   []string{"sum_requests", "dimensions_datetimeFiveMinutes", "dimensions_namespaceId"},
		MaxNumberOfFields: 3,
	}
	got, err := SelectDatasetFields("fixtureDataset", settings, []string{"sum.requests", "dimensions.datetimeFiveMinutes"}, "dimensions.namespaceId")
	if err != nil {
		t.Fatalf("SelectDatasetFields error = %v", err)
	}
	if !slices.Equal(got, []string{"sum.requests", "dimensions.datetimeFiveMinutes", "dimensions.namespaceId"}) {
		t.Fatalf("selected fields = %v", got)
	}

	// Optional field dropped when at field budget.
	tight := settings
	tight.MaxNumberOfFields = 2
	got, err = SelectDatasetFields("fixtureDataset", tight, []string{"sum.requests", "dimensions.datetimeFiveMinutes"}, "dimensions.namespaceId")
	if err != nil || !slices.Equal(got, []string{"sum.requests", "dimensions.datetimeFiveMinutes"}) {
		t.Fatalf("tight budget selected = %v, err=%v", got, err)
	}

	// Missing required field fails.
	if _, err := SelectDatasetFields("fixtureDataset", settings, []string{"sum.missing"}, "dimensions.namespaceId"); err == nil {
		t.Fatal("expected error for missing required field")
	}

	// Required fields over budget fails.
	tooTight := settings
	tooTight.MaxNumberOfFields = 1
	if _, err := SelectDatasetFields("fixtureDataset", tooTight, []string{"sum.requests", "dimensions.datetimeFiveMinutes"}); err == nil {
		t.Fatal("expected error when required fields exceed MaxNumberOfFields")
	}
}

func TestChunkBudgetFields(t *testing.T) {
	settings := DatasetSettings{
		AvailableFields:   []string{"dimensions_datetimeFiveMinutes", "dimensions_scriptName", "sum_errors", "quantiles_wallTimeP50", "quantiles_wallTimeP99"},
		MaxNumberOfFields: 4,
	}
	dims := []string{"dimensions.datetimeFiveMinutes", "dimensions.scriptName"}
	candidates := []string{"sum.errors", "quantiles.wallTimeP50", "quantiles.wallTimeP75", "quantiles.wallTimeP99"}
	chunks := ChunkBudgetFields(settings, dims, candidates, func(s string) string { return s })
	if len(chunks) != 2 {
		t.Fatalf("chunk count = %d, want 2: %+v", len(chunks), chunks)
	}
	if !slices.Equal(chunks[0].Fields, []string{"dimensions.datetimeFiveMinutes", "dimensions.scriptName", "sum.errors", "quantiles.wallTimeP50"}) {
		t.Fatalf("chunk[0].Fields = %v", chunks[0].Fields)
	}
	if !slices.Equal(chunks[1].Fields, []string{"dimensions.datetimeFiveMinutes", "dimensions.scriptName", "quantiles.wallTimeP99"}) {
		t.Fatalf("chunk[1].Fields = %v", chunks[1].Fields)
	}

	// Missing dim or nonpositive capacity returns nil.
	missingDim := settings
	missingDim.AvailableFields = []string{"dimensions_datetimeFiveMinutes", "sum_errors"}
	if got := ChunkBudgetFields(missingDim, dims, candidates, func(s string) string { return s }); got != nil {
		t.Fatalf("expected nil when dim missing, got %+v", got)
	}
	noCap := settings
	noCap.MaxNumberOfFields = 2
	if got := ChunkBudgetFields(noCap, dims, candidates, func(s string) string { return s }); got != nil {
		t.Fatalf("expected nil when capacity is 0, got %+v", got)
	}
}

func TestDepthNumber(t *testing.T) {
	for _, tc := range []struct {
		name      string
		row       map[string]any
		want      float64
		wantExist bool
		wantErr   bool
	}{
		{"valid-json-number", map[string]any{"quantiles": map[string]any{"p50": json.Number("2500")}}, 2500, true, false},
		{"zero", map[string]any{"quantiles": map[string]any{"p50": json.Number("0")}}, 0, true, false},
		{"negative-sentinel", map[string]any{"quantiles": map[string]any{"p50": json.Number("-1")}}, 0, false, false},
		{"negative-float", map[string]any{"quantiles": map[string]any{"p50": float64(-1)}}, 0, false, false},
		{"null", map[string]any{"quantiles": map[string]any{"p50": nil}}, 0, false, false},
		{"missing", map[string]any{"quantiles": map[string]any{}}, 0, false, false},
		{"bad-json-number", map[string]any{"quantiles": map[string]any{"p50": json.Number("not-a-num")}}, 0, false, true},
		{"bad-string", map[string]any{"quantiles": map[string]any{"p50": "not-a-num"}}, 0, false, true},
		{"neg-inf", map[string]any{"quantiles": map[string]any{"p50": math.Inf(-1)}}, 0, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, exists, err := DepthNumber(tc.row, "quantiles.p50")
			if (err != nil) != tc.wantErr || exists != tc.wantExist || got != tc.want {
				t.Fatalf("DepthNumber = (%v, %v, %v), want (%v, %v, err=%v)", got, exists, err, tc.want, tc.wantExist, tc.wantErr)
			}
		})
	}
}
