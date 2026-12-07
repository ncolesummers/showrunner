//go:build integration

// Package local_test checks the local stack that make up starts. See ADR 7.
package local_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	// The development credentials in compose.yaml. They are not secrets.
	clickhouseUser     = "showrunner"
	clickhousePassword = "showrunner"

	// The margin ADR 7 keeps above the longest SLO window.
	retentionMargin = 7 * 24 * time.Hour

	// How long a span may take to become queryable. ADR 7 measured under 8 s.
	spanDeadline = 30 * time.Second
)

// port returns the host port named name: from the environment when it is set
// there, as Compose resolves it, and from ports.env otherwise.
func port(t *testing.T, name string) string {
	t.Helper()
	if v := os.Getenv(name); v != "" {
		return v
	}
	content, err := os.ReadFile("ports.env")
	if err != nil {
		t.Fatalf("read ports.env: %v", err)
	}
	for line := range strings.SplitSeq(string(content), "\n") {
		if v, ok := strings.CutPrefix(line, name+"="); ok {
			return strings.TrimSpace(v)
		}
	}
	t.Fatalf("ports.env has no %s", name)
	return ""
}

// clickhouse runs query over the HTTP interface and returns the trimmed body.
func clickhouse(ctx context.Context, t *testing.T, query string) (string, error) {
	t.Helper()
	endpoint := "http://" + net.JoinHostPort("127.0.0.1", port(t, "CLICKHOUSE_HTTP_PORT")) + "/"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(query))
	if err != nil {
		return "", err
	}
	req.URL.User = url.UserPassword(clickhouseUser, clickhousePassword)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("clickhouse: %s: %s", resp.Status, bytes.TrimSpace(body))
	}
	return strings.TrimSpace(string(body)), nil
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("random bytes: %v", err)
	}
	return hex.EncodeToString(b)
}

type keyValue struct {
	Key   string         `json:"key"`
	Value map[string]any `json:"value"`
}

func stringAttr(key, value string) keyValue {
	return keyValue{Key: key, Value: map[string]any{"stringValue": value}}
}

// otlpSpan returns the OTLP/HTTP JSON body for one server span that started
// at start, with a span attribute and a resource attribute.
func otlpSpan(traceID, spanID string, start time.Time) ([]byte, error) {
	span := map[string]any{
		"traceId":           traceID,
		"spanId":            spanID,
		"name":              "stack.probe",
		"kind":              2,
		"startTimeUnixNano": strconv.FormatInt(start.UnixNano(), 10),
		"endTimeUnixNano":   strconv.FormatInt(start.Add(time.Millisecond).UnixNano(), 10),
		"attributes":        []keyValue{stringAttr("showrunner.event.name", "stack.probe")},
	}
	return json.Marshal(map[string]any{
		"resourceSpans": []any{map[string]any{
			"resource": map[string]any{"attributes": []keyValue{stringAttr("service.name", "stack-test")}},
			"scopeSpans": []any{map[string]any{
				"scope": map[string]any{"name": "stack-test"},
				"spans": []any{span},
			}},
		}},
	})
}

// TestSpanReachesOtelTraces sends one span to the Collector over OTLP/HTTP
// and waits for it in otel_traces, where every SLI query reads.
func TestSpanReachesOtelTraces(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), spanDeadline)
	defer cancel()

	// A new trace ID each run: the stack keeps its data across make down, so
	// a fixed one would find the span of an earlier run.
	traceID := randomHex(t, 16)
	body, err := otlpSpan(traceID, randomHex(t, 8), time.Now())
	if err != nil {
		t.Fatalf("encode span: %v", err)
	}

	endpoint := "http://" + net.JoinHostPort("127.0.0.1", port(t, "COLLECTOR_OTLP_HTTP_PORT")) + "/v1/traces"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("send span: %v. Is the stack up? Run make up", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send span: got %s, want 200 OK", resp.Status)
	}

	// The SLI queries name the table without a database and read both maps.
	query := "SELECT SpanAttributes['showrunner.event.name'], ResourceAttributes['service.name'] " +
		"FROM otel_traces WHERE TraceId = '" + traceID + "' FORMAT TSV"
	const want = "stack.probe\tstack-test"

	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var got string
	var queryErr error
	for {
		got, queryErr = clickhouse(ctx, t, query)
		if queryErr == nil && got == want {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("span %s not in otel_traces after %s: got %q, want %q, last error: %v",
				traceID, spanDeadline, got, want, queryErr)
		case <-tick.C:
		}
	}
}

// TestTraceRetentionCoversSLOWindows reads the TTL from the table, not from
// the Collector's configuration, because the table is what the SLI queries
// read. The exporter sets the TTL only when it creates the table, so a volume
// older than a retention change fails here. See ADR 7.
func TestTraceRetentionCoversSLOWindows(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), spanDeadline)
	defer cancel()

	window, err := longestSLOWindow(filepath.Join("..", "..", "slo"))
	if err != nil {
		t.Fatalf("read SLO windows: %v", err)
	}
	engine, err := clickhouse(ctx, t,
		"SELECT engine_full FROM system.tables WHERE database = currentDatabase() AND name = 'otel_traces' FORMAT TSVRaw")
	if err != nil {
		t.Fatalf("read the table definition: %v. Is the stack up? Run make up", err)
	}
	if engine == "" {
		t.Fatal("otel_traces is not in the current database. Did the Collector start? Run make up")
	}
	got, err := tableTTL(engine)
	if err != nil {
		t.Fatalf("otel_traces: %v", err)
	}
	if want := window + retentionMargin; got < want {
		t.Errorf("otel_traces keeps spans for %s, want at least %s: the longest SLO window, %s, plus %s",
			got, want, window, retentionMargin)
	}
}

// TestPublishedPorts checks that Postgres and NATS answer on the host ports
// in ports.env, and that NATS has JetStream on.
func TestPublishedPorts(t *testing.T) {
	t.Parallel()
	dial := func(t *testing.T, name string) net.Conn {
		t.Helper()
		d := net.Dialer{Timeout: 5 * time.Second}
		conn, err := d.DialContext(t.Context(), "tcp", net.JoinHostPort("127.0.0.1", port(t, name)))
		if err != nil {
			t.Fatalf("dial %s: %v. Is the stack up? Run make up", name, err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatalf("set deadline: %v", err)
		}
		return conn
	}

	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		conn := dial(t, "POSTGRES_PORT")
		// An SSLRequest. Any Postgres answers it with one byte, S or N.
		if _, err := conn.Write([]byte{0, 0, 0, 8, 4, 210, 22, 47}); err != nil {
			t.Fatalf("write SSLRequest: %v", err)
		}
		reply := make([]byte, 1)
		if _, err := io.ReadFull(conn, reply); err != nil {
			t.Fatalf("read the SSLRequest reply: %v", err)
		}
		if reply[0] != 'S' && reply[0] != 'N' {
			t.Errorf("SSLRequest reply = %q, want S or N", reply)
		}
	})

	t.Run("nats", func(t *testing.T) {
		t.Parallel()
		conn := dial(t, "NATS_PORT")
		// A NATS server greets a client with INFO and a JSON object.
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err != nil {
			t.Fatalf("read INFO: %v", err)
		}
		payload, ok := strings.CutPrefix(line, "INFO ")
		if !ok {
			t.Fatalf("first line = %q, want INFO", line)
		}
		var info struct {
			JetStream bool `json:"jetstream"`
		}
		if err := json.Unmarshal([]byte(payload), &info); err != nil {
			t.Fatalf("decode INFO: %v", err)
		}
		if !info.JetStream {
			t.Error("INFO has jetstream false, want true")
		}
	})
}
