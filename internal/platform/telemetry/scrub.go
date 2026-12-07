package telemetry

import (
	"context"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

// scrubbingExporter removes personal data from each span on its way to the
// exporter it wraps. An address is personal data and a query string can hold
// a token, so ADR 2 keeps them inside the process. It filters a span's own
// attributes only, not those of its events or links, and not the text of an
// exception.message.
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
// dropped-attribute count stays as it was. A span with nothing to remove,
// which is most of them, gets its own slice back.
func (s scrubbedSpan) Attributes() []attribute.KeyValue {
	all := s.ReadOnlySpan.Attributes()
	first := slices.IndexFunc(all, func(kv attribute.KeyValue) bool {
		out, keep := scrub(kv)
		return !keep || out.Value != kv.Value
	})
	if first < 0 {
		return all
	}
	kept := make([]attribute.KeyValue, first, len(all))
	copy(kept, all)
	for _, kv := range all[first:] {
		if out, keep := scrub(kv); keep {
			kept = append(kept, out)
		}
	}
	return kept
}

// scrub returns kv as it may leave the process, and false when it may not
// leave at all.
//
//   - client.address, url.query, and anything under network.peer are removed.
//     The prefix covers a peer field a later version adds.
//   - url.full, which HTTP client instrumentation sets, loses its query
//     string and whatever follows it.
func scrub(kv attribute.KeyValue) (attribute.KeyValue, bool) {
	switch {
	case kv.Key == semconv.ClientAddressKey,
		kv.Key == semconv.URLQueryKey,
		strings.HasPrefix(string(kv.Key), "network.peer."):
		return attribute.KeyValue{}, false
	case kv.Key == semconv.URLFullKey && kv.Value.Type() == attribute.STRING:
		if base, _, found := strings.Cut(kv.Value.AsString(), "?"); found {
			return kv.Key.String(base), true
		}
	}
	return kv, true
}
