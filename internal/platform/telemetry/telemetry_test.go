package telemetry

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime/debug"
	"slices"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

const (
	remoteTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	remoteSpanID  = "00f067aa0ba902b7"
)

// setEnv gives a test a known OTEL_* environment and restores the
// OpenTelemetry globals when the test ends. Tests that call it cannot run in
// parallel, because they share the process environment and those globals.
func setEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, key := range []string{
		"OTEL_SERVICE_NAME",
		"OTEL_RESOURCE_ATTRIBUTES",
		"OTEL_TRACES_SAMPLER",
		"OTEL_TRACES_SAMPLER_ARG",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
		"OTEL_EXPORTER_OTLP_HEADERS",
		"OTEL_EXPORTER_OTLP_TRACES_HEADERS",
		"OTEL_EXPORTER_OTLP_COMPRESSION",
		"OTEL_EXPORTER_OTLP_TRACES_COMPRESSION",
	} {
		t.Setenv(key, "")
	}
	for key, value := range env {
		t.Setenv(key, value)
	}
	provider, propagator := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	t.Cleanup(func() {
		otel.SetTracerProvider(provider)
		otel.SetTextMapPropagator(propagator)
	})
}

// startInMemory starts tracing the way Setup does, with an exporter the test
// can read.
func startInMemory(t *testing.T, b build) (*sdktrace.TracerProvider, *tracetest.InMemoryExporter) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	provider, err := start(t.Context(), exporter, b.attributes(nil))
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() {
		if err := provider.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	})
	return provider, exporter
}

// exportOne runs one unit of work whose inbound request carries traceparent,
// and returns the span it exported.
func exportOne(t *testing.T, provider *sdktrace.TracerProvider, exporter *tracetest.InMemoryExporter, traceparent string) tracetest.SpanStub {
	t.Helper()
	header := http.Header{}
	if traceparent != "" {
		header.Set("traceparent", traceparent)
	}
	ctx := otel.GetTextMapPropagator().Extract(t.Context(), propagation.HeaderCarrier(header))
	_, span := otel.Tracer("telemetry_test").Start(ctx, "entry")
	span.End()
	if err := provider.ForceFlush(t.Context()); err != nil {
		t.Fatalf("flush: %v", err)
	}
	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("exported %d spans, want 1", len(spans))
	}
	return spans[0]
}

func TestStartRequiresServiceName(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
	}{
		{name: "unset", env: nil},
		{name: "blank", env: map[string]string{"OTEL_SERVICE_NAME": "  "}},
		{
			name: "only in resource attributes",
			env:  map[string]string{"OTEL_RESOURCE_ATTRIBUTES": "service.name=gateway"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setEnv(t, tt.env)
			before := otel.GetTracerProvider()

			if _, err := Setup(t.Context()); !errors.Is(err, ErrNoServiceName) {
				t.Errorf("Setup error = %v, want ErrNoServiceName", err)
			}
			if otel.GetTracerProvider() != before {
				t.Error("a failed Setup replaced the global tracer provider")
			}
		})
	}
}

func TestStartRejectsMalformedResourceAttributes(t *testing.T) {
	setEnv(t, map[string]string{
		"OTEL_SERVICE_NAME":        "gateway",
		"OTEL_RESOURCE_ATTRIBUTES": "k8s.container.name",
	})

	if _, err := start(t.Context(), tracetest.NewInMemoryExporter(), nil); err == nil {
		t.Error("start accepted OTEL_RESOURCE_ATTRIBUTES with a missing value")
	}
}

func TestResourceHasEnvironmentAndBuildFields(t *testing.T) {
	setEnv(t, map[string]string{
		"OTEL_SERVICE_NAME":        "gateway",
		"OTEL_RESOURCE_ATTRIBUTES": "deployment.environment.name=test,k8s.container.name=gateway,service.version=from-env",
	})
	provider, exporter := startInMemory(t, build{
		version:       "v1.2.3",
		commit:        "0123abc",
		changeID:      "86",
		repositoryURL: "https://github.com/ncolesummers/showrunner",
		pipelineRunID: "9001",
	})

	res := exportOne(t, provider, exporter, "").Resource

	if got := res.SchemaURL(); got != semconv.SchemaURL {
		t.Errorf("schema URL = %q, want %q", got, semconv.SchemaURL)
	}
	want := map[attribute.Key]string{
		// From the environment.
		semconv.ServiceNameKey:               "gateway",
		semconv.DeploymentEnvironmentNameKey: "test",
		semconv.K8SContainerNameKey:          "gateway",
		// From the build. The build owns service.version, so it wins.
		semconv.ServiceVersionKey:       "v1.2.3",
		semconv.VCSRefHeadRevisionKey:   "0123abc",
		semconv.VCSChangeIDKey:          "86",
		semconv.VCSRepositoryURLFullKey: "https://github.com/ncolesummers/showrunner",
		semconv.CICDPipelineRunIDKey:    "9001",
		semconv.TelemetrySDKNameKey:     "opentelemetry",
		semconv.TelemetrySDKLanguageKey: "go",
		semconv.TelemetrySDKVersionKey:  otel.Version(),
	}
	for key, value := range want {
		got, ok := res.Set().Value(key)
		if !ok || got.AsString() != value {
			t.Errorf("resource %s = %q (present %t), want %q", key, got.AsString(), ok, value)
		}
	}
	if res.Len() != len(want) {
		t.Errorf("resource has %d attributes, want %d: %s", res.Len(), len(want), res)
	}
}

func TestInboundTraceparentBecomesRemoteParent(t *testing.T) {
	tests := []struct {
		name  string
		flags string
		env   map[string]string
	}{
		{name: "sampled", flags: "01"},
		{name: "not sampled", flags: "00"},
		{
			name:  "not sampled, and the environment asks for no sampling",
			flags: "00",
			env:   map[string]string{"OTEL_TRACES_SAMPLER": "always_off"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"OTEL_SERVICE_NAME": "gateway"}
			for key, value := range tt.env {
				env[key] = value
			}
			setEnv(t, env)
			provider, exporter := startInMemory(t, build{})

			span := exportOne(t, provider, exporter, "00-"+remoteTraceID+"-"+remoteSpanID+"-"+tt.flags)

			if !span.Parent.IsRemote() {
				t.Error("parent is not remote")
			}
			if got := span.Parent.SpanID().String(); got != remoteSpanID {
				t.Errorf("parent span ID = %s, want %s", got, remoteSpanID)
			}
			if got := span.SpanContext.TraceID().String(); got != remoteTraceID {
				t.Errorf("trace ID = %s, want %s", got, remoteTraceID)
			}
			if !span.SpanContext.IsSampled() {
				t.Error("span is not sampled")
			}
		})
	}
}

func TestStartInstallsBaggagePropagator(t *testing.T) {
	setEnv(t, map[string]string{"OTEL_SERVICE_NAME": "gateway"})
	startInMemory(t, build{})

	fields := otel.GetTextMapPropagator().Fields()
	for _, want := range []string{"traceparent", "tracestate", "baggage"} {
		if !slices.Contains(fields, want) {
			t.Errorf("propagator fields = %v, want %s among them", fields, want)
		}
	}
}

// TestSetupFlushesOnShutdown runs the real exporter against a local server.
// The span is still in the batch processor's queue when shutdown is called.
func TestSetupFlushesOnShutdown(t *testing.T) {
	type request struct {
		path string
		body []byte
	}
	requests := make(chan request, 1)
	collector := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read export request: %v", err)
		}
		requests <- request{path: r.URL.Path, body: body}
	}))
	t.Cleanup(collector.Close)
	setEnv(t, map[string]string{
		"OTEL_SERVICE_NAME":           "flush-test-service",
		"OTEL_EXPORTER_OTLP_ENDPOINT": collector.URL,
	})

	shutdown, err := Setup(t.Context())
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	_, span := otel.Tracer("telemetry_test").Start(t.Context(), "entry")
	span.End()
	select {
	case got := <-requests:
		t.Fatalf("span exported before shutdown, to %s", got.path)
	default:
	}
	if err := shutdown(t.Context()); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	select {
	case got := <-requests:
		if got.path != "/v1/traces" {
			t.Errorf("export path = %s, want /v1/traces", got.path)
		}
		if !bytes.Contains(got.body, []byte("flush-test-service")) {
			t.Error("export request does not carry the service name")
		}
	default:
		t.Fatal("shutdown returned without exporting the buffered span")
	}
}

func TestBuildAttributes(t *testing.T) {
	t.Parallel()
	settings := func(revision, modified string) *debug.BuildInfo {
		return &debug.BuildInfo{
			Main: debug.Module{Version: "v0.0.0-20261206-abcdef"},
			Settings: []debug.BuildSetting{
				{Key: "vcs", Value: "git"},
				{Key: "vcs.revision", Value: revision},
				{Key: "vcs.modified", Value: modified},
			},
		}
	}
	tests := []struct {
		name  string
		build build
		info  *debug.BuildInfo
		want  []attribute.KeyValue
	}{
		{
			name: "ci build",
			build: build{
				version:       "v1.2.3",
				commit:        "0123abc",
				changeID:      "86",
				repositoryURL: "https://github.com/ncolesummers/showrunner",
				pipelineRunID: "9001",
			},
			info: settings("fedcba9", "true"),
			want: []attribute.KeyValue{
				semconv.ServiceVersion("v1.2.3"),
				semconv.VCSRefHeadRevision("0123abc"),
				semconv.VCSChangeID("86"),
				semconv.VCSRepositoryURLFull("https://github.com/ncolesummers/showrunner"),
				semconv.CICDPipelineRunID("9001"),
			},
		},
		{
			name: "local build of a clean tree",
			info: settings("fedcba9", "false"),
			want: []attribute.KeyValue{
				semconv.ServiceVersion("v0.0.0-20261206-abcdef"),
				semconv.VCSRefHeadRevision("fedcba9"),
			},
		},
		{
			name: "local build of a modified tree",
			info: settings("fedcba9", "true"),
			want: []attribute.KeyValue{
				semconv.ServiceVersion("v0.0.0-20261206-abcdef"),
			},
		},
		{
			name: "no version control stamp",
			info: &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}},
			want: []attribute.KeyValue{semconv.ServiceVersion("(devel)")},
		},
		{name: "no build info", info: nil, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := tt.build.attributes(tt.info)
			if !slices.Equal(got, tt.want) {
				t.Errorf("attributes = %v, want %v", got, tt.want)
			}
		})
	}
}
