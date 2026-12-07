package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"sync"

	"go.opentelemetry.io/otel/trace"
)

// errUnreported is the exception on a 5xx whose handler reported no error.
var errUnreported = errors.New("5xx response with no reported error")

// Handler makes the request's entry span the wide event named event. It goes
// inside the otelhttp wrap, around one route's handler, and sets the contract
// fields from ADR 2 on the span otelhttp started.
//
// The response status decides the outcome: a 5xx is an error and anything
// else is ok. On a 5xx the error passed to ReportError gives error.type and
// the exception event.
//
// Handler recovers a panic, records it as an error, logs the value and the
// stack, and answers 500 if nothing was sent yet. Without that, otelhttp
// would never see a status code. It passes http.ErrAbortHandler on. The log
// line goes to the default slog logger, so a service that builds its own
// logger calls slog.SetDefault.
//
// The ResponseWriter a handler gets supports Flush and
// http.ResponseController. It does not pass on http.Hijacker or
// io.ReaderFrom to a type assertion.
func Handler(event string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		span := trace.SpanFromContext(ctx)
		begin(span, event)

		rep := &report{}
		rw := &statusWriter{ResponseWriter: w}
		defer func() {
			if v := recover(); v != nil {
				fail(span, errPanic)
				if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(v)
				}
				slog.ErrorContext(ctx, "handler panicked", "event", event, "panic", v, "stack", string(debug.Stack()))
				if rw.status == 0 {
					rw.WriteHeader(http.StatusInternalServerError)
				}
				return
			}
			if rw.status < http.StatusInternalServerError {
				succeed(span)
				return
			}
			err := rep.first()
			if err == nil {
				err = errUnreported
			}
			fail(span, err)
		}()
		next.ServeHTTP(rw, r.WithContext(context.WithValue(ctx, reportKey{}, rep)))
	})
}

// ReportError tells the wide event which error is behind a 5xx response. A
// handler calls it before it writes the status. The first error reported
// wins. Wrap err with Classify to give it an error.type. Its message goes on
// the exception event, so it must hold no secret, token, or personal data.
//
// ReportError does not change the outcome: a response below 500 is ok
// whatever was reported. Outside Handler it does nothing.
func ReportError(ctx context.Context, err error) {
	if rep, ok := ctx.Value(reportKey{}).(*report); ok && err != nil {
		rep.set(err)
	}
}

type reportKey struct{}

// report holds the error a handler reported for one request.
type report struct {
	mu  sync.Mutex
	err error
}

func (r *report) set(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err == nil {
		r.err = err
	}
}

func (r *report) first() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

// statusWriter remembers the status code a handler sent. Only the handler's
// goroutine may use it, like any ResponseWriter.
type statusWriter struct {
	http.ResponseWriter
	status int // 0 until a final status is sent
}

func (w *statusWriter) WriteHeader(code int) {
	// A 1xx other than 101 is informational, and a final status follows it.
	if w.status == 0 && (code >= 200 || code == http.StatusSwitchingProtocols) {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	w.sent()
	return w.ResponseWriter.Write(p)
}

// Flush keeps a handler's w.(http.Flusher) working.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		w.sent()
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the writer underneath.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// sent records the 200 that a write or a flush sends when no status was set.
func (w *statusWriter) sent() {
	if w.status == 0 {
		w.status = http.StatusOK
	}
}
