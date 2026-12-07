package slo_test

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"

	"github.com/ncolesummers/showrunner/internal/platform/telemetry/wideevent"
)

var (
	// anyAccess finds every read of an attribute map, in any form.
	anyAccess = regexp.MustCompile(`\b(Span|Resource)Attributes\b`)
	// spanKey is the one form of read the check can verify.
	spanKey = regexp.MustCompile(`\bSpanAttributes\['([^']+)'\]`)
	eventEq = regexp.MustCompile(`SpanAttributes\['showrunner\.event\.name'\]\s*==?\s*'([^']+)'`)
	eventIn = regexp.MustCompile(`(?i)SpanAttributes\['showrunner\.event\.name'\]\s+IN\s*\(([^)]*)\)`)
	quoted  = regexp.MustCompile(`'([^']+)'`)
	orNot   = regexp.MustCompile(`(?i)\b(OR|NOT)\b`)
)

// checkQueries checks the query of every ClickHouse metric source in an
// OpenSLO file. Like findRefs, it walks the raw document, and it skips the
// free-form labels and annotations, where a key named query is not SQL.
func checkQueries(docs []any) error {
	var msgs []string
	var walk func(node any, path string)
	walk = func(node any, path string) {
		switch n := node.(type) {
		case map[any]any:
			for k, v := range n {
				key := fmt.Sprint(k)
				child := key
				if path != "" {
					child = path + "." + key
				}
				if (key == "labels" || key == "annotations") && (path == "metadata" || strings.HasSuffix(path, ".metadata")) {
					continue
				}
				if key == "metricSource" {
					if q, ok := clickhouseQuery(v); ok {
						if err := checkQuery(q); err != nil {
							msgs = append(msgs, child+".spec.query: "+err.Error())
						}
					}
					continue
				}
				walk(v, child)
			}
		case []any:
			for i, v := range n {
				walk(v, fmt.Sprintf("%s[%d]", path, i))
			}
		}
	}
	for _, doc := range docs {
		walk(doc, "")
	}
	slices.Sort(msgs)
	errs := make([]error, 0, len(msgs))
	for _, m := range msgs {
		errs = append(errs, errors.New(m))
	}
	return errors.Join(errs...)
}

// clickhouseQuery returns the query of a metric source whose type is
// clickhouse.
func clickhouseQuery(source any) (string, bool) {
	m, ok := source.(map[any]any)
	if !ok || m["type"] != "clickhouse" {
		return "", false
	}
	spec, ok := m["spec"].(map[any]any)
	if !ok {
		return "", false
	}
	q, ok := spec["query"].(string)
	return q, ok
}

// checkQuery checks an SLI query against the wide event registry. ADR 2 says
// an SLI query finds wide events by showrunner.event.name, so the query must
// filter on at least one event, and every span field it reads must be a field
// of every event it names. The check reads text, not SQL, so it accepts only
// what it can verify: reads in the form SpanAttributes['key'], and a WHERE
// clause joined by AND, so the event filter holds for every row counted.
func checkQuery(q string) error {
	for _, m := range anyAccess.FindAllStringSubmatch(q, -1) {
		if m[1] == "Resource" {
			return errors.New("query reads ResourceAttributes, which the registry does not describe yet")
		}
	}
	keys := spanKey.FindAllStringSubmatch(q, -1)
	if len(anyAccess.FindAllString(q, -1)) != len(keys) {
		return errors.New("query reads SpanAttributes without a single-quoted key right after it, so the check cannot verify it")
	}
	if m := orNot.FindString(q); m != "" {
		return fmt.Errorf("query uses %s, so the check cannot show its event filter holds for every row: join conditions with AND", strings.ToUpper(m))
	}

	var events []string
	for _, m := range eventEq.FindAllStringSubmatch(q, -1) {
		events = append(events, m[1])
	}
	for _, m := range eventIn.FindAllStringSubmatch(q, -1) {
		for _, name := range quoted.FindAllStringSubmatch(m[1], -1) {
			events = append(events, name[1])
		}
	}
	if len(events) == 0 {
		return errors.New("query names no wide event: filter on SpanAttributes['showrunner.event.name']")
	}

	var errs []error
	seen := map[string]bool{}
	for _, name := range events {
		def, ok := wideevent.Events[name]
		if !ok {
			errs = append(errs, fmt.Errorf("%s is not in telemetry/registry", name))
			continue
		}
		for _, m := range keys {
			msg := fmt.Sprintf("%s is not a field of %s", m[1], name)
			if _, ok := def.Fields[attribute.Key(m[1])]; !ok && !seen[msg] {
				seen[msg] = true
				errs = append(errs, errors.New(msg))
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
		{
			name:    "a space before the bracket",
			query:   "SELECT count() FROM otel_traces WHERE " + release + " AND SpanAttributes ['box.item_count'] > 0",
			wantErr: "single-quoted key",
		},
		{
			name:    "a read through a function",
			query:   "SELECT count() FROM otel_traces WHERE " + release + " AND arrayElement(SpanAttributes, 'box.item_count') > 0",
			wantErr: "single-quoted key",
		},
		{
			name:    "OR next to the event filter",
			query:   "SELECT count() FROM otel_traces WHERE " + release + " OR 1=1",
			wantErr: "OR",
		},
		{
			name:    "lowercase or",
			query:   "SELECT count() FROM otel_traces WHERE " + release + " or 1=1",
			wantErr: "OR",
		},
		{
			name:    "NOT around the event filter",
			query:   "SELECT count() FROM otel_traces WHERE NOT " + release,
			wantErr: "NOT",
		},
		{
			name:  "the == operator",
			query: "SELECT count() FROM otel_traces WHERE SpanAttributes['showrunner.event.name'] == 'loot.release_box' AND SpanAttributes['box.id'] != ''",
		},
		{
			name:  "IN with fields both events carry",
			query: "SELECT count() FROM otel_traces WHERE SpanAttributes['showrunner.event.name'] IN ('loot.release_box', 'loot.open_box') AND SpanAttributes['box.id'] != ''",
		},
		{
			name:    "IN with a field one event lacks",
			query:   "SELECT count() FROM otel_traces WHERE SpanAttributes['showrunner.event.name'] IN ('loot.release_box', 'loot.open_box') AND SpanAttributes['box.release.trigger'] != ''",
			wantErr: "box.release.trigger is not a field of loot.open_box",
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

func TestCheckQueries(t *testing.T) {
	t.Parallel()

	const bad = "SELECT count() FROM otel_traces WHERE SpanAttributes['showrunner.event.name'] = 'loot.release_box' AND SpanAttributes['box.item_count'] > 0"

	tests := []struct {
		name    string
		doc     string
		wantErr string
	}{
		{
			name: "an annotation named query is not SQL",
			doc:  "metadata:\n  annotations:\n    query: see the dashboard\n",
		},
		{
			name: "a query for another source is not checked",
			doc:  "spec:\n  metricSource:\n    type: prometheus\n    spec:\n      query: sum(rate(x[5m]))\n",
		},
		{
			name:    "a ClickHouse query is checked and named by its path",
			doc:     "spec:\n  good:\n    metricSource:\n      type: clickhouse\n      spec:\n        query: \"" + bad + "\"\n",
			wantErr: "spec.good.metricSource.spec.query: box.item_count is not a field of loot.release_box",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			docs, err := decodeStrict([]byte(tt.doc))
			if err != nil {
				t.Fatal(err)
			}
			err = checkQueries(docs)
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
