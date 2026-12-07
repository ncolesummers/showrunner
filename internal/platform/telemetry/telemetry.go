// Package telemetry starts tracing for a service, as ADR 5 describes.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

// ErrNoServiceName means the process was started without OTEL_SERVICE_NAME.
var ErrNoServiceName = errors.New("telemetry: OTEL_SERVICE_NAME is not set")

// Setup starts tracing and installs it as the process's global tracer
// provider and propagator. Spans go to the OTLP/HTTP endpoint that the
// OTEL_EXPORTER_OTLP_* variables name. It does not read OTEL_SDK_DISABLED, and
// neither does the SDK.
//
// The caller runs the returned function before the process exits. It exports
// the spans still in the queue.
func Setup(ctx context.Context) (shutdown func(context.Context) error, err error) {
	if strings.TrimSpace(os.Getenv("OTEL_SERVICE_NAME")) == "" {
		return nil, ErrNoServiceName
	}
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("telemetry: create the exporter: %w", err)
	}
	info, _ := debug.ReadBuildInfo()
	provider, err := start(ctx, exporter, stamped.attributes(info))
	if err != nil {
		return nil, errors.Join(err, exporter.Shutdown(ctx))
	}
	return provider.Shutdown, nil
}

// start builds the tracer provider around exporter and installs the globals.
// It is Setup without the choice of exporter, so a test can read the spans.
func start(ctx context.Context, exporter sdktrace.SpanExporter, buildAttrs []attribute.KeyValue) (*sdktrace.TracerProvider, error) {
	// Later options win, so the build's service.version beats one in
	// OTEL_RESOURCE_ATTRIBUTES. Any error is fatal, including a malformed
	// OTEL_RESOURCE_ATTRIBUTES, which would otherwise lose fields silently.
	res, err := resource.New(ctx,
		resource.WithSchemaURL(semconv.SchemaURL),
		resource.WithFromEnv(),
		resource.WithTelemetrySDK(),
		resource.WithAttributes(buildAttrs...),
	)
	if err != nil {
		return nil, fmt.Errorf("telemetry: build the resource: %w", err)
	}

	provider := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		// The default sampler follows the caller's sampled flag, and a flag of 0
		// would erase the wide event. This also overrides OTEL_TRACES_SAMPLER.
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithBatcher(scrubbingExporter{exporter}),
		// Ending a span while a panic unwinds would copy the panic value onto
		// it, and the value can hold anything. Handler and RunJob record a
		// panic themselves, with a fixed message.
		sdktrace.WithoutPanicRecording(),
	)
	otel.SetTracerProvider(provider)
	// Until a propagator is set, the global one drops every inbound traceparent.
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	return provider, nil
}
