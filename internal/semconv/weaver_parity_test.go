package semconv

import (
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

type weaverRegistryFile struct {
	Groups []weaverGroup `yaml:"groups"`
}

type weaverGroup struct {
	ID         string            `yaml:"id"`
	Type       string            `yaml:"type"`
	Name       string            `yaml:"name"`
	MetricName string            `yaml:"metric_name"`
	Brief      string            `yaml:"brief"`
	Unit       string            `yaml:"unit"`
	SpanKind   string            `yaml:"span_kind"`
	Attributes []weaverAttribute `yaml:"attributes"`
}

type weaverAttribute struct {
	ID string `yaml:"id"`
}

func TestWeaverRegistryParityWithSemconv(t *testing.T) {
	registryDir := filepath.Join("..", "..", "telemetry", "registry")

	var attrFile, metricFile, spanFile, eventFile weaverRegistryFile
	loadRegistryYAML(t, filepath.Join(registryDir, "attributes.yaml"), &attrFile)
	loadRegistryYAML(t, filepath.Join(registryDir, "metrics.yaml"), &metricFile)
	loadRegistryYAML(t, filepath.Join(registryDir, "spans.yaml"), &spanFile)
	loadRegistryYAML(t, filepath.Join(registryDir, "events.yaml"), &eventFile)

	// Names imported from the shared exporter registry are listed in shared.yaml,
	// with their definitions in the pinned dependency.
	var shared struct {
		Imports struct {
			Metrics []string `yaml:"metrics"`
		} `yaml:"imports"`
	}
	loadRegistryYAML(t, filepath.Join(registryDir, "shared.yaml"), &shared)

	// 1. Attributes: every registry attribute + pinned upstream v1.43.0 refs must match Attr* constants.
	registryAttrs := map[string]struct{}{
		"service.name":        {},
		"service.version":     {},
		"service.instance.id": {},
		"error.type":          {},
		// Defined by the imported registry.io.m7kni.exporter group.
		"io.m7kni.exporter.collector.name": {},
	}
	for _, g := range attrFile.Groups {
		if g.Type != "attribute_group" {
			continue
		}
		for _, a := range g.Attributes {
			registryAttrs[a.ID] = struct{}{}
		}
	}
	attrConsts := semanticStringConstants(t, "Attr")
	semconvAttrs := make(map[string]string, len(attrConsts))
	for name, val := range attrConsts {
		semconvAttrs[val] = name
		if !IsAttribute(val) {
			t.Errorf("attribute %s (%s) is not registered in IsAttribute", name, val)
		}
	}
	compareKeySets(t, "attributes (registry vs internal/semconv)", registryAttrs, semconvAttrs)

	// 2. Metrics: every registry metric must match Metric* constants and Metric(name) Unit/Description.
	registryMetrics := make(map[string]weaverGroup)
	for _, g := range metricFile.Groups {
		if g.Type != "metric" {
			continue
		}
		registryMetrics[g.MetricName] = g
	}
	for _, name := range shared.Imports.Metrics {
		spec, ok := Metric(name)
		if !ok {
			t.Errorf("imported metric %s missing from metadata.go", name)
			continue
		}
		// Unit and description come from the generated constants; semconv-check
		// holds those to the pinned registry.
		registryMetrics[name] = weaverGroup{MetricName: name, Unit: spec.Unit, Brief: spec.Description}
	}
	metricConsts := semanticStringConstants(t, "Metric")
	semconvMetrics := make(map[string]string, len(metricConsts))
	for name, val := range metricConsts {
		semconvMetrics[val] = name
		spec, ok := Metric(val)
		if !ok {
			t.Errorf("metric %s (%s) missing from metadata.go", name, val)
			continue
		}
		if reg, exists := registryMetrics[val]; exists {
			if spec.Unit != reg.Unit {
				t.Errorf("metric %s unit = %q, registry has %q", val, spec.Unit, reg.Unit)
			}
			if spec.Description != strings.TrimSpace(reg.Brief) {
				t.Errorf("metric %s description = %q, registry has %q", val, spec.Description, strings.TrimSpace(reg.Brief))
			}
		}
	}
	compareKeySets(t, "metrics (registry vs internal/semconv)", registryMetrics, semconvMetrics)

	// 3. Events: every registry event must match Event* constants.
	registryEvents := make(map[string]struct{})
	for _, g := range eventFile.Groups {
		if g.Type == "event" {
			registryEvents[g.Name] = struct{}{}
		}
	}
	eventConsts := semanticStringConstants(t, "Event")
	semconvEvents := make(map[string]string, len(eventConsts))
	for name, val := range eventConsts {
		semconvEvents[val] = name
	}
	compareKeySets(t, "events (registry vs internal/semconv)", registryEvents, semconvEvents)

	// 4. Fixed cf2otel spans: every span.cf2otel.* must match Span* constants.
	registrySpans := make(map[string]struct{})
	for _, g := range spanFile.Groups {
		if g.Type == "span" && strings.HasPrefix(g.ID, "span.cf2otel.") {
			registrySpans[strings.TrimPrefix(g.ID, "span.")] = struct{}{}
		}
	}
	spanConsts := semanticStringConstants(t, "Span")
	semconvSpans := make(map[string]string, len(spanConsts))
	for name, val := range spanConsts {
		semconvSpans[val] = name
	}
	compareKeySets(t, "spans (registry vs internal/semconv)", registrySpans, semconvSpans)

	// 5. Generated package internal/telemetry/semconv must match the same string values.
	genDir := filepath.Join("..", "telemetry", "semconv")
	genConsts := generatedPackageStringConstants(t, genDir)
	for _, m := range metricFile.Groups {
		if m.Type == "metric" && !genConsts["Name"][m.MetricName] {
			t.Errorf("generated internal/telemetry/semconv missing metric name %q", m.MetricName)
		}
	}
	for _, g := range attrFile.Groups {
		if g.Type != "attribute_group" {
			continue
		}
		for _, a := range g.Attributes {
			if !genConsts["Key"][a.ID] {
				t.Errorf("generated internal/telemetry/semconv missing attribute key %q", a.ID)
			}
		}
	}
	for _, e := range eventFile.Groups {
		if e.Type == "event" && !genConsts["Event"][e.Name] {
			t.Errorf("generated internal/telemetry/semconv missing event %q", e.Name)
		}
	}
	for name := range registrySpans {
		if !genConsts["Span"][name] {
			t.Errorf("generated internal/telemetry/semconv missing span %q", name)
		}
	}

	// 6. Pin exact contract counts and representative published/emitted names against zero drift.
	if len(semconvMetrics) != 152 {
		t.Errorf("metric count = %d, want 152", len(semconvMetrics))
	}
	if len(semconvAttrs) != 254 {
		t.Errorf("attribute count = %d, want 254", len(semconvAttrs))
	}
	if len(semconvEvents) != 13 {
		t.Errorf("event count = %d, want 13", len(semconvEvents))
	}
	if len(semconvSpans) != 2 {
		t.Errorf("fixed span count = %d, want 2", len(semconvSpans))
	}
	for label, got := range map[string]string{
		"ServiceName":           ServiceName,
		"AttrServiceName":       AttrServiceName,
		"AttrEventName":         AttrEventName,
		"AttrWindowOutcome":     AttrWindowOutcome,
		"AttrErrorType":         AttrErrorType,
		"AttrAccessUserEmail":   AttrAccessUserEmail,
		"AttrGenAIOperation":    AttrGenAIOperation,
		"MetricAPIRequests":     MetricAPIRequests,
		"MetricHTTPRequests":    MetricHTTPRequests,
		"MetricGenAIDuration":   MetricGenAIDuration,
		"SpanPoll":              SpanPoll,
		"SpanAPIRequest":        SpanAPIRequest,
		"EventPoll":             EventPoll,
		"EventGenAIContent":     EventGenAIContent,
		"EventAIGatewayRequest": EventAIGatewayRequest,
	} {
		want := map[string]string{
			"ServiceName":           "cf2otel",
			"AttrServiceName":       "service.name",
			"AttrEventName":         "event_name",
			"AttrWindowOutcome":     "outcome",
			"AttrErrorType":         "error.type",
			"AttrAccessUserEmail":   "cloudflare.access.user.email",
			"AttrGenAIOperation":    "gen_ai.operation.name",
			"MetricAPIRequests":     "cf2otel.api.requests",
			"MetricHTTPRequests":    "cloudflare.http.requests",
			"MetricGenAIDuration":   "gen_ai.client.operation.duration",
			"SpanPoll":              "cf2otel.poll",
			"SpanAPIRequest":        "cf2otel.api.request",
			"EventPoll":             "cf2otel.poll.completed",
			"EventGenAIContent":     "gen_ai.client.inference.operation.details",
			"EventAIGatewayRequest": "cloudflare.ai_gateway.request",
		}[label]
		if got != want {
			t.Errorf("%s = %q, want %q", label, got, want)
		}
	}
}

func loadRegistryYAML(t *testing.T, path string, dst any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if err := yaml.Unmarshal(data, dst); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
}

func compareKeySets[A any, B any](t *testing.T, label string, want map[string]A, got map[string]B) {
	t.Helper()
	var missing, extra []string
	for k := range want {
		if _, ok := got[k]; !ok {
			missing = append(missing, k)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			extra = append(extra, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 {
		t.Errorf("%s missing in internal/semconv: %v", label, missing)
	}
	if len(extra) > 0 {
		t.Errorf("%s missing in telemetry/registry: %v", label, extra)
	}
}

func generatedPackageStringConstants(t *testing.T, dir string) map[string]map[string]bool {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatalf("glob %s: %v", dir, err)
	}
	fset := token.NewFileSet()
	files := make([]*ast.File, 0, len(paths))
	for _, p := range paths {
		f, err := parser.ParseFile(fset, p, nil, parser.AllErrors)
		if err != nil {
			t.Fatalf("parse %s: %v", p, err)
		}
		files = append(files, f)
	}
	info := &types.Info{Defs: make(map[*ast.Ident]types.Object)}
	cfg := types.Config{Importer: importer.ForCompiler(fset, "gc", moduleExportLookup(t, filepath.Join("..", "telemetry", "semconv")))}
	if _, err := cfg.Check("github.com/rknightion/cf2otel/internal/telemetry/semconv", fset, files, info); err != nil {
		t.Fatalf("type-check generated semconv package: %v", err)
	}
	out := map[string]map[string]bool{
		"Key":   {},
		"Name":  {},
		"Event": {},
		"Span":  {},
	}
	for _, f := range files {
		for _, decl := range f.Decls {
			group, ok := decl.(*ast.GenDecl)
			if !ok || group.Tok != token.CONST {
				continue
			}
			for _, spec := range group.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, ident := range vs.Names {
					c, ok := info.Defs[ident].(*types.Const)
					if !ok || c.Val().Kind() != constant.String {
						continue
					}
					val := constant.StringVal(c.Val())
					for suffix := range out {
						if strings.HasSuffix(ident.Name, suffix) {
							out[suffix][val] = true
						}
					}
				}
			}
		}
	}
	return out
}
