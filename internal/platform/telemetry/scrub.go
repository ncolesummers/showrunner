package telemetry

import (
	"context"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

// scrubbingExporter removes personal data from each span on its way to the
// exporter it wraps. An address is personal data and a query string can hold
// a token, so ADR 2 keeps them inside the process. It filters a span's own
// attributes only, not those of its events or links.
type scrubbingExporter struct {
	sdktrace.SpanExporter
}

func (e scrubbingExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	scrubbed := make([]sdktrace.ReadOnlySpan, len(spans))
	for i, span := range spans {
		scrubbed[i] = scrubbedSpan{span}
	}
	return e.SpanExporter.ExportSpans(ctx, scrubbed)
}

// scrubbedSpan is a span without its personal data. ReadOnlySpan has an
// unexported method, so embedding one is the only way to implement it.
type scrubbedSpan struct {
	sdktrace.ReadOnlySpan
}

// Attributes returns the span's attributes without the personal ones. The
// dropped-attribute count stays as it was.
func (s scrubbedSpan) Attributes() []attribute.KeyValue {
	all := s.ReadOnlySpan.Attributes()
	kept := make([]attribute.KeyValue, 0, len(all))
	for _, kv := range all {
		if !isPersonal(kv.Key) {
			kept = append(kept, kv)
		}
	}
	return kept
}

// isPersonal reports whether key is client.address, url.query, or anything
// under network.peer, which covers a peer field a later version adds.
func isPersonal(key attribute.Key) bool {
	return key == semconv.ClientAddressKey ||
		key == semconv.URLQueryKey ||
		strings.HasPrefix(string(key), "network.peer.")
}
