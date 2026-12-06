// Package telemetry owns the Prometheus registry and the OpenTelemetry tracer provider (01 §3).
// Metrics are always on. Tracing is off unless an OTLP endpoint is configured through the standard
// OTEL_EXPORTER_OTLP_* environment variables, so a default install sends nothing anywhere.
package telemetry

import (
	"context"
	"os"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
	"go.opentelemetry.io/otel/trace"
)

// Telemetry bundles what the rest of the process needs to emit signals.
type Telemetry struct {
	Registry *prometheus.Registry
	Tracer   trace.Tracer
	Provider trace.TracerProvider
	sdk      *sdktrace.TracerProvider
}

// Options configures New. Exporter overrides the environment, which tests use.
type Options struct {
	ServiceVersion string
	Exporter       sdktrace.SpanExporter
}

// New creates the registry (with Go runtime and process collectors) and a tracer provider.
func New(ctx context.Context, o Options) (*Telemetry, error) {
	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))

	exp := o.Exporter
	if exp == nil && tracingConfigured() {
		var err error
		if exp, err = otlptracehttp.New(ctx); err != nil {
			return nil, err
		}
	}
	opts := []sdktrace.TracerProviderOption{sdktrace.WithResource(resource.NewSchemaless(
		semconv.ServiceName("frk"), semconv.ServiceVersion(o.ServiceVersion)))}
	if exp != nil {
		opts = append(opts, sdktrace.WithBatcher(exp))
	}
	tp := sdktrace.NewTracerProvider(opts...)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	return &Telemetry{Registry: reg, Tracer: tp.Tracer("frk"), Provider: tp, sdk: tp}, nil
}

func tracingConfigured() bool {
	return os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" || os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") != ""
}

// Flush exports pending spans without shutting down.
func (t *Telemetry) Flush(ctx context.Context) error {
	if t == nil || t.sdk == nil {
		return nil
	}
	return t.sdk.ForceFlush(ctx)
}

// Shutdown flushes pending spans and stops the exporter.
func (t *Telemetry) Shutdown(ctx context.Context) error {
	if t == nil || t.sdk == nil {
		return nil
	}
	return t.sdk.Shutdown(ctx)
}
