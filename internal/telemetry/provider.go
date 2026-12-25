package telemetry

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploggrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/metric"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/rknightion/cf2otel/internal/semconv"
)

type ProviderOptions struct {
	Endpoint, Protocol, InstanceID, Token, ServiceVersion, InstanceUUID string
	Headers                                                             map[string]string
	Interval                                                            time.Duration
	// CardinalityLimit is per instrument: zero preserves the SDK default,
	// negative disables the limit, and positive sets the global SDK limit.
	CardinalityLimit                  int
	MetricDenylist, AttributeDenylist []string
	// PrometheusReader adds pull export alongside the unchanged OTLP reader.
	// Once registered, its shutdown is owned by this provider.
	PrometheusReader sdkmetric.Reader
}
type Providers struct {
	Emitter    Emitter
	metrics    *sdkmetric.MeterProvider
	logs       *sdklog.LoggerProvider
	process    *sdklog.LoggerProvider
	policy     *denyPolicy
	traces     *sdktrace.TracerProvider
	operations *sdktrace.TracerProvider
	hook       *exportObserver
}

func NewProviders(ctx context.Context, o ProviderOptions) (*Providers, error) {
	readerOwned := o.PrometheusReader != nil
	defer func() {
		if readerOwned {
			cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = o.PrometheusReader.Shutdown(cleanup)
		}
	}()
	for _, name := range o.MetricDenylist {
		if _, ok := semconv.Metric(name); !ok {
			return nil, fmt.Errorf("unknown metric deny key %q", name)
		}
	}
	for _, name := range o.AttributeDenylist {
		if !semconv.IsAttribute(name) {
			return nil, fmt.Errorf("unknown attribute deny key %q", name)
		}
	}
	policy := newDenyPolicy(o.MetricDenylist, o.AttributeDenylist)
	if o.Endpoint == "" {
		return nil, errors.New("OTLP endpoint required")
	}
	h := map[string]string{}
	for k, v := range o.Headers {
		h[k] = v
	}
	if o.InstanceID != "" && o.Token != "" {
		h["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(o.InstanceID+":"+o.Token))
	}
	base := strings.TrimRight(o.Endpoint, "/")
	var mx sdkmetric.Exporter
	var lx, plx sdklog.Exporter
	var tx, ox sdktrace.SpanExporter
	var err error
	switch o.Protocol {
	case "", "http", "http/protobuf":
		u, parseErr := url.ParseRequestURI(base)
		if parseErr != nil {
			return nil, parseErr
		}
		if len(h) > 0 && u.Scheme != "https" {
			return nil, errors.New("credential-bearing OTLP endpoint must use https")
		}
		if u.Host == "" {
			return nil, errors.New("OTLP endpoint requires a host")
		}
		metricsClient, logsClient, tracesClient := otlpHTTPClient("METRICS"), otlpHTTPClient("LOGS"), otlpHTTPClient("TRACES")
		mx, err = otlpmetrichttp.New(ctx, otlpmetrichttp.WithEndpointURL(base+"/v1/metrics"), otlpmetrichttp.WithHeaders(h), otlpmetrichttp.WithHTTPClient(metricsClient))
		if err != nil {
			return nil, err
		}
		lx, err = otlploghttp.New(ctx, otlploghttp.WithEndpointURL(base+"/v1/logs"), otlploghttp.WithHeaders(h), otlploghttp.WithHTTPClient(logsClient), otlploghttp.WithRetry(otlploghttp.RetryConfig{Enabled: false}))
		if err != nil {
			return nil, err
		}
		plx, err = otlploghttp.New(ctx, otlploghttp.WithEndpointURL(base+"/v1/logs"), otlploghttp.WithHeaders(h), otlploghttp.WithHTTPClient(logsClient))
		if err != nil {
			return nil, err
		}
		tx, err = otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(base+"/v1/traces"), otlptracehttp.WithHeaders(h), otlptracehttp.WithHTTPClient(tracesClient), otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}))
		if err != nil {
			return nil, err
		}
		ox, err = otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(base+"/v1/traces"), otlptracehttp.WithHeaders(h), otlptracehttp.WithHTTPClient(tracesClient), otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}))
		if err != nil {
			return nil, err
		}
	case "grpc":
		u, parseErr := url.ParseRequestURI(base)
		if parseErr != nil {
			return nil, parseErr
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return nil, errors.New("gRPC endpoint must be an http or https URL")
		}
		if u.Host == "" {
			return nil, errors.New("OTLP endpoint requires a host")
		}
		if len(h) > 0 && u.Scheme != "https" {
			return nil, errors.New("credential-bearing OTLP endpoint must use https")
		}
		// Use WithEndpointURL so the URL scheme overrides any OTEL_EXPORTER_OTLP*_INSECURE
		// or OTEL_EXPORTER_OTLP*_ENDPOINT environment variable and never downgrades TLS.
		metricOpts := []otlpmetricgrpc.Option{otlpmetricgrpc.WithEndpointURL(base), otlpmetricgrpc.WithHeaders(h)}
		logOpts := []otlploggrpc.Option{otlploggrpc.WithEndpointURL(base), otlploggrpc.WithHeaders(h)}
		traceOpts := []otlptracegrpc.Option{otlptracegrpc.WithEndpointURL(base), otlptracegrpc.WithHeaders(h), otlptracegrpc.WithRetry(otlptracegrpc.RetryConfig{Enabled: false})}
		if u.Scheme == "http" {
			metricOpts = append(metricOpts, otlpmetricgrpc.WithInsecure())
			logOpts = append(logOpts, otlploggrpc.WithInsecure())
			traceOpts = append(traceOpts, otlptracegrpc.WithInsecure())
		}
		mx, err = otlpmetricgrpc.New(ctx, metricOpts...)
		if err != nil {
			return nil, err
		}
		commitLogOpts := append([]otlploggrpc.Option(nil), logOpts...)
		commitLogOpts = append(commitLogOpts, otlploggrpc.WithRetry(otlploggrpc.RetryConfig{Enabled: false}))
		lx, err = otlploggrpc.New(ctx, commitLogOpts...)
		if err != nil {
			return nil, err
		}
		plx, err = otlploggrpc.New(ctx, logOpts...)
		if err != nil {
			return nil, err
		}
		tx, err = otlptracegrpc.New(ctx, traceOpts...)
		if err != nil {
			return nil, err
		}
		ox, err = otlptracegrpc.New(ctx, traceOpts...)
		if err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("unsupported OTLP protocol")
	}
	// OTEL_RESOURCE_ATTRIBUTES is merged in by the SDK providers (see TestResourceAttributesFromEnvironment).
	res, err := resource.New(ctx, resource.WithAttributes(attribute.String(semconv.AttrServiceName, semconv.ServiceName), attribute.String(semconv.AttrServiceVersion, o.ServiceVersion), attribute.String(semconv.AttrServiceInstanceID, o.InstanceUUID)))
	if err != nil {
		return nil, err
	}
	if o.Interval <= 0 {
		o.Interval = 15 * time.Second
	}
	hook := &exportObserver{}
	overflow := &cardinalityExporter{Exporter: mx, lastWarning: make(map[string]time.Time), omitInstrument: policy.attribute(semconv.AttrInstrument)}
	mx = observedMetricExporter{Exporter: overflow, hook: hook}
	lx = observedLogExporter{Exporter: lx, hook: hook}
	lx = newBoundedLogExporter(lx)
	tx = observedTraceExporter{SpanExporter: tx, hook: hook}
	metricOptions := []sdkmetric.Option{sdkmetric.WithResource(res), sdkmetric.WithReader(sdkmetric.NewPeriodicReader(mx, sdkmetric.WithInterval(o.Interval)))}
	if o.PrometheusReader != nil {
		metricOptions = append(metricOptions, sdkmetric.WithReader(o.PrometheusReader))
	}
	if o.CardinalityLimit != 0 {
		metricOptions = append(metricOptions, sdkmetric.WithCardinalityLimit(o.CardinalityLimit))
	}
	mp := sdkmetric.NewMeterProvider(metricOptions...)
	readerOwned = false // The SDK now owns reader shutdown, including errors below.
	spec, _ := semconv.Metric(semconv.MetricCardinalityOverflows)
	if !policy.metric(semconv.MetricCardinalityOverflows) {
		counter, err := mp.Meter(semconv.ServiceName).Int64Counter(semconv.MetricCardinalityOverflows, metric.WithUnit(spec.Unit), metric.WithDescription(spec.Description))
		if err != nil {
			return nil, errors.Join(err, mp.Shutdown(ctx), lx.Shutdown(ctx), plx.Shutdown(ctx), tx.Shutdown(ctx), ox.Shutdown(ctx))
		}
		overflow.setCounter(counter)
	}
	// The log SDK's batch queue drops records on overflow without reporting the
	// loss through ForceFlush. Synchronous bounded export retains backpressure.
	lp := sdklog.NewLoggerProvider(sdklog.WithResource(res), sdklog.WithProcessor(sdklog.NewSimpleProcessor(lx)))
	tp := sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(tx, sdktrace.WithBlocking()))
	op := sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(operationalTraceExporter{SpanExporter: ox, hook: hook}, sdktrace.WithBlocking()))
	emitter := NewEmitter(mp.Meter(semconv.ServiceName), lp.Logger(semconv.ServiceName), tp.Tracer(semconv.ServiceName)).(*otelEmitter)
	// Process logs are diagnostics: batched, outside the commit export
	// observer, so their loss or failure never fails a checkpoint commit.
	pp := sdklog.NewLoggerProvider(sdklog.WithResource(res), sdklog.WithProcessor(sdklog.NewBatchProcessor(plx)))
	return &Providers{Emitter: filterEmitterWithPolicy(emitter, policy), metrics: mp, logs: lp, process: pp, policy: policy, traces: tp, operations: op, hook: hook}, nil
}
func otlpHTTPClient(signal string) *http.Client {
	timeout := 10 * time.Second
	for _, key := range []string{"OTEL_EXPORTER_OTLP_" + signal + "_TIMEOUT", "OTEL_EXPORTER_OTLP_TIMEOUT"} {
		if ms, err := strconv.Atoi(os.Getenv(key)); err == nil && ms > 0 {
			timeout = time.Duration(ms) * time.Millisecond
			break
		}
	}
	// The configured endpoint is the only destination for exports and their
	// headers, so a redirect response fails the export.
	noRedirect := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return &http.Client{Transport: http.DefaultTransport, Timeout: timeout, CheckRedirect: noRedirect}
	}
	transport := base.Clone()
	transport.HTTP2 = &http.HTTP2Config{SendPingTimeout: 10 * time.Second, PingTimeout: 5 * time.Second}
	if rootCAs, certs := otlpEnvTLS(signal); rootCAs != nil || certs != nil {
		if transport.TLSClientConfig == nil {
			transport.TLSClientConfig = &tls.Config{}
		}
		if rootCAs != nil {
			transport.TLSClientConfig.RootCAs = rootCAs
		}
		if certs != nil {
			transport.TLSClientConfig.Certificates = certs
		}
	}
	return &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: noRedirect}
}

func otlpEnvTLS(signal string) (*x509.CertPool, []tls.Certificate) {
	var rootCAs *x509.CertPool
	var errs []error
	for _, key := range []string{"OTEL_EXPORTER_OTLP_" + signal + "_CERTIFICATE", "OTEL_EXPORTER_OTLP_CERTIFICATE"} {
		if path := os.Getenv(key); path != "" {
			pem, err := os.ReadFile(path) //nolint:gosec // Operator-configured OTLP CA path, as in the OTel SDK.
			if err == nil {
				rootCAs = x509.NewCertPool()
				if !rootCAs.AppendCertsFromPEM(pem) {
					rootCAs, err = nil, errors.New("certificate not added")
				}
			}
			errs = append(errs, err)
			break
		}
	}
	var certs []tls.Certificate
	for _, prefix := range []string{"OTEL_EXPORTER_OTLP_" + signal + "_", "OTEL_EXPORTER_OTLP_"} {
		certPath, keyPath := os.Getenv(prefix+"CLIENT_CERTIFICATE"), os.Getenv(prefix+"CLIENT_KEY")
		if certPath != "" && keyPath != "" {
			cert, err := tls.LoadX509KeyPair(certPath, keyPath)
			if err == nil {
				certs = []tls.Certificate{cert}
			}
			errs = append(errs, err)
			break
		}
	}
	if err := errors.Join(errs...); err != nil {
		otel.Handle(fmt.Errorf("failed to load TLS: %w", err))
		return nil, nil
	}
	return rootCAs, certs
}

func (p *Providers) SetExportObserver(fn func(context.Context, string, error)) {
	p.hook.Set(fn)
}

// BeginCommit captures export failures that can occur before ForceFlush returns.
func (p *Providers) BeginCommit() uint64 { return p.hook.snapshot() }
func (p *Providers) FlushCommit(ctx context.Context, since uint64) error {
	// The source signals have separate providers and transports. Flush both
	// concurrently, but join both acknowledgements before checking the observer
	// or allowing the caller to advance its checkpoint.
	var logErr, traceErr error
	var wg sync.WaitGroup
	wg.Go(func() { logErr = p.logs.ForceFlush(ctx) })
	wg.Go(func() { traceErr = p.traces.ForceFlush(ctx) })
	wg.Wait()
	var failures []error
	if logErr != nil {
		failures = append(failures, &ExportFailure{Signal: "logs", Err: logErr})
	}
	if traceErr != nil {
		failures = append(failures, &ExportFailure{Signal: "traces", Err: traceErr})
	}
	if backgroundErr := p.hook.failedSince(since); backgroundErr != nil {
		failures = append(failures, backgroundErr)
	}
	return errors.Join(failures...)
}
func (p *Providers) Shutdown(ctx context.Context) error {
	// Required source signals get the caller's budget before diagnostics can
	// spend it. Even callers without a deadline have a bounded shutdown.
	sourceCtx, sourceCancel := context.WithTimeout(ctx, 10*time.Second)
	sourceErr := errors.Join(p.logs.Shutdown(sourceCtx), p.traces.Shutdown(sourceCtx), p.metrics.Shutdown(sourceCtx))
	sourceCancel()
	diagnosticCtx, diagnosticCancel := context.WithTimeout(ctx, 2*time.Second)
	defer diagnosticCancel()
	var opErr error
	if p.operations != nil {
		opErr = p.operations.Shutdown(diagnosticCtx)
	}
	return errors.Join(sourceErr, opErr, p.process.Shutdown(diagnosticCtx))
}

// ProcessLogHandler tees the process logger to OTLP as cf2otel.process.log.
func (p *Providers) ProcessLogHandler(next slog.Handler) slog.Handler {
	return newProcessLogHandler(next, p.process.Logger(semconv.ServiceName), !p.policy.attribute(semconv.AttrEventName))
}
