package telemetry

import (
	"slices"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// The provider that start builds must not hand the exporter the fields ADR 2
// calls personal data, whatever instrumentation set them.
func TestPersonalDataDoesNotReachTheExporter(t *testing.T) {
	setEnv(t, map[string]string{"OTEL_SERVICE_NAME": "gateway"})
	provider, exporter := startInMemory(t, build{})

	_, span := otel.Tracer("scrub_test").Start(t.Context(), "GET /crawlers/{id}", trace.WithAttributes(
		attribute.String("http.request.method", "GET"),
		attribute.String("client.address", "203.0.113.7"),
		attribute.String("network.peer.address", "203.0.113.7"),
		attribute.Int("network.peer.port", 51234),
		attribute.String("network.protocol.version", "1.1"),
	))
	span.SetAttributes(
		attribute.String("url.path", "/crawlers/c_1"),
		attribute.String("url.query", "token=hunter2"),
		attribute.String("network.peer.future_field", "203.0.113.7"),
		attribute.Int("http.response.status_code", 200),
	)
	span.End()
	if err := provider.ForceFlush(t.Context()); err != nil {
		t.Fatalf("flush: %v", err)
	}

	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("exported %d spans, want 1", len(spans))
	}
	var got []string
	for _, kv := range spans[0].Attributes {
		got = append(got, string(kv.Key))
	}
	slices.Sort(got)
	want := []string{"http.request.method", "http.response.status_code", "network.protocol.version", "url.path"}
	if !slices.Equal(got, want) {
		t.Errorf("exported attribute keys = %v, want %v", got, want)
	}
	// ADR 5: a removed key is not a dropped attribute.
	if spans[0].DroppedAttributes != 0 {
		t.Errorf("dropped attributes = %d, want 0", spans[0].DroppedAttributes)
	}
	if spans[0].Name != "GET /crawlers/{id}" {
		t.Errorf("name = %q, want the span's own", spans[0].Name)
	}
}

func TestIsPersonal(t *testing.T) {
	t.Parallel()
	tests := map[attribute.Key]bool{
		"client.address":           true,
		"network.peer.address":     true,
		"network.peer.port":        true,
		"url.query":                true,
		"client.port":              false,
		"network.peer":             false,
		"network.protocol.version": false,
		"server.address":           false,
		"url.path":                 false,
		"url.query.count":          false,
	}
	for key, want := range tests {
		if got := isPersonal(key); got != want {
			t.Errorf("isPersonal(%q) = %t, want %t", key, got, want)
		}
	}
}
