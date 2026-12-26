package config

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/knadh/koanf/parsers/yaml"
)

func TestPublishedExamplesCoverConfigSurface(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	example := readYAMLMap(t, filepath.Join(repoRoot, "config.example.yaml"))
	chart := readYAMLMap(t, filepath.Join(repoRoot, "charts", "cf2otel", "values.yaml"))

	collectors := nestedYAMLMap(t, example, "collectors")
	var missingCollectors []string
	for name := range Default().Collectors {
		if _, ok := collectors[name]; !ok {
			missingCollectors = append(missingCollectors, name)
		}
	}
	sort.Strings(missingCollectors)
	if len(missingCollectors) > 0 {
		t.Errorf("config.example.yaml omits registered collectors: %s", strings.Join(missingCollectors, ", "))
	}

	chartConfig := nestedYAMLMap(t, chart, "config")
	configType := reflect.TypeFor[Config]()
	var missingSections []string
	for field := range configType.Fields() {
		section, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
		if section == "" || section == "-" {
			continue
		}
		if _, ok := chartConfig[section]; !ok {
			missingSections = append(missingSections, section)
		}
	}
	sort.Strings(missingSections)
	if len(missingSections) > 0 {
		t.Errorf("Helm values config omits internal/config sections: %s", strings.Join(missingSections, ", "))
	}

	chartCollectors := nestedYAMLMap(t, chartConfig, "collectors")
	defaults := Default()
	var missingChartCollectors []string
	for name, want := range defaults.Collectors {
		raw, ok := chartCollectors[name]
		if !ok {
			missingChartCollectors = append(missingChartCollectors, name)
			continue
		}
		entry, ok := raw.(map[string]any)
		if !ok {
			t.Errorf("Helm values config.collectors.%s has type %T, want a mapping", name, raw)
			continue
		}
		enabled, hasEnabled := entry["enabled"].(bool)
		if !hasEnabled {
			t.Errorf("Helm values config.collectors.%s omits boolean enabled", name)
		} else if enabled != want.Enabled {
			t.Errorf("Helm values config.collectors.%s.enabled = %t, want %t", name, enabled, want.Enabled)
		}
		if want.InitialLookback == 0 && want.MaxWindow == 0 {
			if _, has := entry["initial_lookback"]; has {
				t.Errorf("Helm values snapshot collector %s must not define initial_lookback", name)
			}
			if _, has := entry["max_window"]; has {
				t.Errorf("Helm values snapshot collector %s must not define max_window", name)
			}
		}
	}
	sort.Strings(missingChartCollectors)
	if len(missingChartCollectors) > 0 {
		t.Errorf("Helm values config.collectors omits registered collectors: %s", strings.Join(missingChartCollectors, ", "))
	}

	var unknownChartCollectors []string
	for name := range chartCollectors {
		if _, ok := defaults.Collectors[name]; !ok {
			unknownChartCollectors = append(unknownChartCollectors, name)
		}
	}
	sort.Strings(unknownChartCollectors)
	if len(unknownChartCollectors) > 0 {
		t.Errorf("Helm values config.collectors lists unknown collectors: %s", strings.Join(unknownChartCollectors, ", "))
	}

	rendered, err := yaml.Parser().Marshal(chartConfig)
	if err != nil {
		t.Fatalf("marshal Helm values config: %v", err)
	}
	renderedPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(renderedPath, rendered, 0o600); err != nil {
		t.Fatalf("write rendered Helm config: %v", err)
	}
	loaded, err := Load(renderedPath)
	if err != nil {
		t.Fatalf("load rendered Helm config: %v", err)
	}
	if !reflect.DeepEqual(loaded.Collectors, defaults.Collectors) {
		t.Errorf("Helm values config.collectors differs from Default().Collectors:\ngot:  %+v\nwant: %+v", loaded.Collectors, defaults.Collectors)
	}
	loaded.Cloudflare.AccountID = "test-account"
	loaded.Cloudflare.APIToken = "test-token"
	if err := loaded.Validate(); err != nil {
		t.Errorf("validate rendered Helm config: %v", err)
	}
}

func readYAMLMap(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	parsed, err := yaml.Parser().Unmarshal(data)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return parsed
}

func nestedYAMLMap(t *testing.T, parent map[string]any, key string) map[string]any {
	t.Helper()
	value, ok := parent[key]
	if !ok {
		t.Fatalf("YAML is missing %q section", key)
	}
	child, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("YAML section %q has type %T, want a mapping", key, value)
	}
	return child
}
