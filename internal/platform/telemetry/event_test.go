package telemetry

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/ncolesummers/showrunner/internal/platform/telemetry/wideevent"
)

// contract is what a test expects of a wide event's contract fields.
type contract struct {
	event     string
	subsystem string
	outcome   string
	errorType string // "" when the outcome is ok
	exception string // exception.message; "" when the outcome is ok
}

// checkContract asserts the contract fields, both sides of the error.type
// condition, the exception event, and the span status.
func checkContract(t *testing.T, span tracetest.SpanStub, want contract) {
	t.Helper()
	got := map[attribute.Key]string{}
	for _, kv := range span.Attributes {
		got[kv.Key] = kv.Value.AsString()
	}
	for key, value := range map[attribute.Key]string{
		wideevent.ShowrunnerEventNameKey: want.event,
		wideevent.ShowrunnerSubsystemKey: want.subsystem,
		wideevent.ShowrunnerOutcomeKey:   want.outcome,
	} {
		if got[key] != value {
			t.Errorf("%s = %q, want %q", key, got[key], value)
		}
	}
	errorType, hasErrorType := got["error.type"]
	if hasErrorType != (want.outcome == "error") {
		t.Errorf("error.type present = %t with outcome %q", hasErrorType, want.outcome)
	}
	if errorType != want.errorType {
		t.Errorf("error.type = %q, want %q", errorType, want.errorType)
	}

	var messages []string
	for _, event := range span.Events {
		if event.Name != "exception" {
			continue
		}
		// Only the message: no exception.type, which would be a Go type name.
		if len(event.Attributes) != 1 || event.Attributes[0].Key != "exception.message" {
			t.Errorf("exception event attributes = %v, want only exception.message", event.Attributes)
			continue
		}
		messages = append(messages, event.Attributes[0].Value.AsString())
	}
	switch {
	case want.exception == "" && len(messages) != 0:
		t.Errorf("exception events = %q, want none", messages)
	case want.exception != "" && (len(messages) != 1 || messages[0] != want.exception):
		t.Errorf("exception messages = %q, want one, %q", messages, want.exception)
	}

	wantCode := codes.Unset
	if want.outcome == "error" {
		wantCode = codes.Error
	}
	if span.Status.Code != wantCode || span.Status.Description != "" {
		t.Errorf("status = %v %q, want %v with no description", span.Status.Code, span.Status.Description, wantCode)
	}
}

// serve runs handler inside a span that stands in for the otelhttp wrap, and
// returns the response and that span. The provider is private to the test.
func serve(t *testing.T, handler http.Handler) (*httptest.ResponseRecorder, tracetest.SpanStub) {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() {
		if err := provider.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	})
	ctx, span := provider.Tracer("event_test").Start(t.Context(), "POST", trace.WithSpanKind(trace.SpanKindServer))
	response := httptest.NewRecorder()
	func() {
		defer span.End()
		handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodPost, "/boxes/b_1/open", nil))
	}()
	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("exported %d spans, want 1", len(spans))
	}
	return response, spans[0]
}

func TestHandlerSetsContractFields(t *testing.T) {
	t.Parallel()
	errStore := errors.New("store unavailable")
	const errorStore ErrorType = "store_unavailable"

	tests := []struct {
		name       string
		handler    http.HandlerFunc
		wantStatus int
		want       contract
	}{
		{
			name:       "ok with no write",
			handler:    func(http.ResponseWriter, *http.Request) {},
			wantStatus: http.StatusOK,
			want:       contract{outcome: "ok"},
		},
		{
			name: "ok with a body",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "{}")
			},
			wantStatus: http.StatusOK,
			want:       contract{outcome: "ok"},
		},
		{
			name: "4xx is ok",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "no such box", http.StatusNotFound)
			},
			wantStatus: http.StatusNotFound,
			want:       contract{outcome: "ok"},
		},
		{
			name: "4xx with a reported error is still ok",
			handler: func(w http.ResponseWriter, r *http.Request) {
				ReportError(r.Context(), errStore)
				w.WriteHeader(http.StatusConflict)
			},
			wantStatus: http.StatusConflict,
			want:       contract{outcome: "ok"},
		},
		{
			name: "5xx with a classified error",
			handler: func(w http.ResponseWriter, r *http.Request) {
				ReportError(r.Context(), Classify(errorStore, errStore))
				w.WriteHeader(http.StatusServiceUnavailable)
			},
			wantStatus: http.StatusServiceUnavailable,
			want:       contract{outcome: "error", errorType: "store_unavailable", exception: "store unavailable"},
		},
		{
			name: "5xx with a classified error wrapped again",
			handler: func(w http.ResponseWriter, r *http.Request) {
				ReportError(r.Context(), fmt.Errorf("open box: %w", Classify(errorStore, errStore)))
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantStatus: http.StatusInternalServerError,
			want:       contract{outcome: "error", errorType: "store_unavailable", exception: "open box: store unavailable"},
		},
		{
			name: "5xx with an unclassified error",
			handler: func(w http.ResponseWriter, r *http.Request) {
				ReportError(r.Context(), errStore)
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantStatus: http.StatusInternalServerError,
			want:       contract{outcome: "error", errorType: "unclassified", exception: "store unavailable"},
		},
		{
			name: "5xx keeps the first reported error",
			handler: func(w http.ResponseWriter, r *http.Request) {
				ReportError(r.Context(), Classify(errorStore, errStore))
				ReportError(r.Context(), errors.New("later"))
				ReportError(r.Context(), nil)
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantStatus: http.StatusInternalServerError,
			want:       contract{outcome: "error", errorType: "store_unavailable", exception: "store unavailable"},
		},
		{
			name: "5xx with nothing reported",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadGateway)
			},
			wantStatus: http.StatusBadGateway,
			want:       contract{outcome: "error", errorType: "unclassified", exception: "5xx response with no reported error"},
		},
		{
			name: "only the first status counts",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNotFound)
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantStatus: http.StatusNotFound,
			want:       contract{outcome: "ok"},
		},
		{
			name: "an informational status is not the response's status",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusEarlyHints)
				w.WriteHeader(http.StatusServiceUnavailable)
			},
			// httptest's recorder keeps the first code. A real server sends
			// the 103 and then the 503, which is what the span must show.
			wantStatus: http.StatusEarlyHints,
			want:       contract{outcome: "error", errorType: "unclassified", exception: "5xx response with no reported error"},
		},
		{
			name: "switching protocols is final",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusSwitchingProtocols)
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantStatus: http.StatusSwitchingProtocols,
			want:       contract{outcome: "ok"},
		},
		{
			name: "a flush sends 200",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.(http.Flusher).Flush()
				w.WriteHeader(http.StatusInternalServerError)
			},
			wantStatus: http.StatusOK,
			want:       contract{outcome: "ok"},
		},
		{
			name: "the response controller reaches the writer",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				if err := http.NewResponseController(w).Flush(); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
				}
			},
			wantStatus: http.StatusOK,
			want:       contract{outcome: "ok"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			response, span := serve(t, Handler("loot.open_box", tt.handler))
			if response.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", response.Code, tt.wantStatus)
			}
			tt.want.event, tt.want.subsystem = "loot.open_box", "loot"
			checkContract(t, span, tt.want)
		})
	}
}

// captureLogs sends the default logger's output to a buffer for one test. A
// test that calls it cannot run in parallel.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

// catching runs next and keeps what it panicked with, as net/http would.
func catching(recovered *any, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() { *recovered = recover() }()
		next.ServeHTTP(w, r)
	})
}

func isAbort(recovered any) bool {
	err, ok := recovered.(error)
	return ok && errors.Is(err, http.ErrAbortHandler)
}

func TestHandlerRecoversPanic(t *testing.T) {
	want := contract{event: "loot.open_box", subsystem: "loot", outcome: "error", errorType: "panic", exception: "panic"}

	tests := []struct {
		name       string
		handler    http.HandlerFunc
		wantStatus int
		wantAbort  bool
	}{
		{
			name:       "before a write",
			handler:    func(http.ResponseWriter, *http.Request) { panic("crawler c_1 has no box") },
			wantStatus: http.StatusInternalServerError,
		},
		{
			// The client already has part of a response. Ending it cleanly
			// would make it look whole, so the connection must be dropped.
			name: "after the header",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusAccepted)
				panic("crawler c_1 has no box")
			},
			wantStatus: http.StatusAccepted,
			wantAbort:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureLogs(t)
			var recovered any
			response, span := serve(t, catching(&recovered, Handler("loot.open_box", tt.handler)))
			if response.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", response.Code, tt.wantStatus)
			}
			if tt.wantAbort != isAbort(recovered) || (!tt.wantAbort && recovered != nil) {
				t.Errorf("Handler panicked with %v, want abort = %t", recovered, tt.wantAbort)
			}
			checkContract(t, span, want)
			// The panic value can hold anything, so it goes to the log and
			// never onto the span.
			for _, want := range []string{"crawler c_1 has no box", "event_test.go"} {
				if !strings.Contains(logs.String(), want) {
					t.Errorf("log does not contain %q:\n%s", want, logs)
				}
			}
		})
	}
}

// An abort is how a handler stops on purpose, so it is not a panic class.
func TestHandlerPassesOnAbort(t *testing.T) {
	logs := captureLogs(t)
	var recovered any
	_, span := serve(t, catching(&recovered, Handler("loot.open_box", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))))
	if !isAbort(recovered) {
		t.Errorf("recovered %v, want http.ErrAbortHandler", recovered)
	}
	checkContract(t, span, contract{event: "loot.open_box", subsystem: "loot", outcome: "error", errorType: "aborted", exception: "handler aborted"})
	if logs.Len() != 0 {
		t.Errorf("an abort was logged:\n%s", logs)
	}
}

// plainWriter is a ResponseWriter that cannot flush.
type plainWriter struct{ header http.Header }

func (w plainWriter) Header() http.Header       { return w.header }
func (plainWriter) Write(p []byte) (int, error) { return len(p), nil }
func (plainWriter) WriteHeader(int)             {}

func TestStatusWriterFlush(t *testing.T) {
	t.Parallel()

	t.Run("not supported underneath", func(t *testing.T) {
		t.Parallel()
		w := &statusWriter{ResponseWriter: plainWriter{header: http.Header{}}}
		if err := http.NewResponseController(w).Flush(); !errors.Is(err, http.ErrNotSupported) {
			t.Errorf("Flush error = %v, want http.ErrNotSupported", err)
		}
		w.Flush() // must not panic
		if w.status != 0 {
			t.Errorf("status = %d after a flush that sent nothing, want 0", w.status)
		}
	})

	t.Run("supported underneath", func(t *testing.T) {
		t.Parallel()
		recorder := httptest.NewRecorder()
		w := &statusWriter{ResponseWriter: recorder}
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("Flush error = %v", err)
		}
		if !recorder.Flushed || w.status != http.StatusOK {
			t.Errorf("flushed = %t, status = %d, want true and 200", recorder.Flushed, w.status)
		}
	})
}

func TestReportErrorOutsideHandler(t *testing.T) {
	t.Parallel()
	ReportError(t.Context(), errors.New("ignored")) // must not panic
}

func TestClassify(t *testing.T) {
	t.Parallel()
	if err := Classify(ErrorPanic, nil); err != nil {
		t.Errorf("Classify(nil) = %v, want nil", err)
	}
	cause := errors.New("cause")
	err := Classify("timeout", cause)
	if !errors.Is(err, cause) {
		t.Errorf("Classify hides its cause from errors.Is")
	}
	if err.Error() != "cause" {
		t.Errorf("message = %q, want the cause's", err.Error())
	}
}

// exportedSpan calls run under a provider built by start, and returns the one
// span it exported.
func exportedSpan(t *testing.T, run func()) tracetest.SpanStub {
	t.Helper()
	setEnv(t, map[string]string{"OTEL_SERVICE_NAME": "floors"})
	provider, exporter := startInMemory(t, build{})
	run()
	if err := provider.ForceFlush(t.Context()); err != nil {
		t.Fatalf("flush: %v", err)
	}
	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("exported %d spans, want 1", len(spans))
	}
	return spans[0]
}

func TestRunJob(t *testing.T) {
	errLate := errors.New("countdown store timed out")

	tests := []struct {
		name string
		err  error // what the job returns
		want contract
	}{
		{
			name: "ok",
			want: contract{outcome: "ok"},
		},
		{
			name: "classified error",
			err:  Classify("timeout", errLate),
			want: contract{outcome: "error", errorType: "timeout", exception: "countdown store timed out"},
		},
		{
			name: "unclassified error",
			err:  errLate,
			want: contract{outcome: "error", errorType: "unclassified", exception: "countdown store timed out"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var inJob trace.SpanContext
			var err error
			span := exportedSpan(t, func() {
				err = RunJob(t.Context(), "floors.collapse_floor", func(ctx context.Context) error {
					inJob = trace.SpanContextFromContext(ctx)
					return tt.err
				})
			})
			if !errors.Is(err, tt.err) {
				t.Errorf("RunJob returned %v, want %v", err, tt.err)
			}
			if span.Name != "floors.collapse_floor" || span.SpanKind != trace.SpanKindInternal {
				t.Errorf("span = %q %v, want floors.collapse_floor internal", span.Name, span.SpanKind)
			}
			if span.Parent.IsValid() {
				t.Errorf("job span has a parent")
			}
			if inJob.SpanID() != span.SpanContext.SpanID() {
				t.Errorf("the job did not run inside the entry span")
			}
			tt.want.event, tt.want.subsystem = "floors.collapse_floor", "floors"
			checkContract(t, span, tt.want)
		})
	}
}

func TestRunJobPassesOnPanic(t *testing.T) {
	var recovered any
	span := exportedSpan(t, func() {
		defer func() { recovered = recover() }()
		_ = RunJob(t.Context(), "floors.collapse_floor", func(context.Context) error {
			panic("floor 3 is gone")
		})
	})
	if recovered != "floor 3 is gone" {
		t.Errorf("recovered %v, want the job's panic value", recovered)
	}
	checkContract(t, span, contract{event: "floors.collapse_floor", subsystem: "floors", outcome: "error", errorType: "panic", exception: "panic"})
}

// runtime.Goexit ends the goroutine without a return or a panic. The outcome
// is a required field, so the span must still get one.
func TestRunJobRecordsGoexit(t *testing.T) {
	span := exportedSpan(t, func() {
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = RunJob(t.Context(), "floors.collapse_floor", func(context.Context) error {
				runtime.Goexit()
				return nil
			})
		}()
		<-done
	})
	checkContract(t, span, contract{event: "floors.collapse_floor", subsystem: "floors", outcome: "error", errorType: "unclassified", exception: "job exited without returning"})
}

// A span ended by a bare defer while a panic unwinds would get the panic
// value as an exception event from the SDK. The provider turns that off.
func TestStartKeepsPanicValuesOffSpans(t *testing.T) {
	span := exportedSpan(t, func() {
		defer func() { _ = recover() }()
		_, span := otel.Tracer("event_test").Start(t.Context(), "child")
		defer span.End()
		panic("crawler c_1 has no box")
	})
	if len(span.Events) != 0 {
		t.Errorf("span events = %v, want none", span.Events)
	}
}
