package slo_test

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"

	"github.com/ncolesummers/showrunner/internal/platform/telemetry/wideevent"
)

var (
	eventFilter = regexp.MustCompile(`SpanAttributes\['showrunner\.event\.name'\]\s*=\s*'([^']+)'`)
	spanKey     = regexp.MustCompile(`SpanAttributes\['([^']+)'\]`)
	anyAccess   = regexp.MustCompile(`(Span|Resource)Attributes\[`)
)

// checkQueries runs checkQuery on every query string in an OpenSLO file.
func checkQueries(docs []any) error {
	var errs []error
	var walk func(node any)
	walk = func(node any) {
		switch n := node.(type) {
		case map[any]any:
			for k, v := range n {
				if q, ok := v.(string); ok && fmt.Sprint(k) == "query" {
					if err := checkQuery(q); err != nil {
						errs = append(errs, err)
					}
					continue
				}
				walk(v)
			}
		case []any:
			for _, v := range n {
				walk(v)
			}
		}
	}
	for _, doc := range docs {
		walk(doc)
	}
	return errors.Join(errs...)
}

// checkQuery checks an SLI query against the wide event registry. ADR 2 says
// an SLI query finds wide events by showrunner.event.name, so the query must
// name at least one event, and every span field it reads must be a field of
// every event it names.
func checkQuery(q string) error {
	if strings.Contains(q, "ResourceAttributes[") {
		return errors.New("query reads ResourceAttributes, which the registry does not describe yet")
	}
	keys := spanKey.FindAllStringSubmatch(q, -1)
	if n := len(anyAccess.FindAllString(q, -1)); n != len(keys) {
		return errors.New("query reads a span field without a single-quoted key, so the check cannot verify it")
	}

	var events []string
	for _, m := range eventFilter.FindAllStringSubmatch(q, -1) {
		events = append(events, m[1])
	}
	if len(events) == 0 {
		return errors.New("query names no wide event: filter on SpanAttributes['showrunner.event.name']")
	}

	var errs []error
	for _, name := range events {
		def, ok := wideevent.Events[name]
		if !ok {
			errs = append(errs, fmt.Errorf("%s is not in telemetry/registry", name))
			continue
		}
		for _, m := range keys {
			if _, ok := def.Fields[attribute.Key(m[1])]; !ok {
				errs = append(errs, fmt.Errorf("%s is not a field of %s", m[1], name))
			}
		}
	}
	return errors.Join(errs...)
}

func TestCheckQuery(t *testing.T) {
	t.Parallel()

	const release = "SpanAttributes['showrunner.event.name'] = 'loot.release_box'"

	tests := []struct {
		name    string
		query   string
		wantErr string
	}{
		{
			name:  "fields of the event it names",
			query: "SELECT uniqExact(SpanAttributes['box.id']) FROM otel_traces WHERE " + release + " AND toInt64OrNull(SpanAttributes['box.release.latency_ms']) <= 5000",
		},
		{
			name:    "no event named",
			query:   "SELECT count() FROM otel_traces WHERE SpanAttributes['box.id'] != ''",
			wantErr: "names no wide event",
		},
		{
			name:    "an event the registry lacks",
			query:   "SELECT count() FROM otel_traces WHERE SpanAttributes['showrunner.event.name'] = 'loot.lose_box'",
			wantErr: "loot.lose_box is not in telemetry/registry",
		},
		{
			name:    "a field the event does not carry",
			query:   "SELECT count() FROM otel_traces WHERE " + release + " AND SpanAttributes['box.item_count'] > 0",
			wantErr: "box.item_count is not a field of loot.release_box",
		},
		{
			name:    "a resource field",
			query:   "SELECT count() FROM otel_traces WHERE " + release + " AND ResourceAttributes['service.name'] = 'loot'",
			wantErr: "ResourceAttributes",
		},
		{
			name:    "a key the check cannot read",
			query:   "SELECT count() FROM otel_traces WHERE " + release + ` AND SpanAttributes["box.id"] != ''`,
			wantErr: "single-quoted key",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := checkQuery(tt.query)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}
