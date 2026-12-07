package telemetry

import (
	"slices"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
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
		attribute.String("url.full", "https://loot.internal/boxes?token=hunter2#top"),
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
		// A client span's url.full keeps everything but the query.
		if want := "https://loot.internal/boxes"; kv.Key == "url.full" && kv.Value.AsString() != want {
			t.Errorf("url.full = %q, want %q", kv.Value.AsString(), want)
		}
	}
	slices.Sort(got)
	want := []string{"http.request.method", "http.response.status_code", "network.protocol.version", "url.full", "url.path"}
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

func TestScrub(t *testing.T) {
	t.Parallel()
	removed := attribute.KeyValue{}
	tests := []struct {
		in, want attribute.KeyValue
	}{
		{attribute.String("client.address", "203.0.113.7"), removed},
		{attribute.String("network.peer.address", "203.0.113.7"), removed},
		{attribute.Int("network.peer.port", 51234), removed},
		{attribute.String("network.peer.future_field", "x"), removed},
		{attribute.String("url.query", "token=hunter2"), removed},
		{attribute.String("url.full", "https://h/p?token=hunter2"), attribute.String("url.full", "https://h/p")},
		{attribute.String("url.full", "https://h/p?"), attribute.String("url.full", "https://h/p")},
		{attribute.String("url.full", "https://h/p"), attribute.String("url.full", "https://h/p")},
		{attribute.Int("url.full", 7), attribute.Int("url.full", 7)},
		{attribute.Int("client.port", 51234), attribute.Int("client.port", 51234)},
		{attribute.String("network.peer", "x"), attribute.String("network.peer", "x")},
		{attribute.String("network.protocol.version", "1.1"), attribute.String("network.protocol.version", "1.1")},
		{attribute.String("server.address", "loot.internal"), attribute.String("server.address", "loot.internal")},
		{attribute.String("url.path", "/p"), attribute.String("url.path", "/p")},
		{attribute.Int("url.query.count", 2), attribute.Int("url.query.count", 2)},
	}
	for _, tt := range tests {
		got, keep := scrub(tt.in)
		if keep != tt.want.Valid() {
			t.Errorf("scrub(%s) keep = %t, want %t", tt.in.Key, keep, tt.want.Valid())
		}
		if keep && got != tt.want {
			t.Errorf("scrub(%s=%s) = %s, want %s", tt.in.Key, tt.in.Value.String(), got.Value.String(), tt.want.Value.String())
		}
	}
}

// A span with nothing to remove costs no copy of its attributes.
func TestScrubbedSpanReusesCleanAttributes(t *testing.T) {
	t.Parallel()
	clean := []attribute.KeyValue{attribute.String("url.path", "/p"), attribute.String("url.full", "https://h/p")}
	got := scrubbedSpan{tracetest.SpanStub{Attributes: clean}.Snapshot()}.Attributes()
	if len(got) != len(clean) || &got[0] != &clean[0] {
		t.Errorf("Attributes() copied a slice that had nothing to remove")
	}
}
