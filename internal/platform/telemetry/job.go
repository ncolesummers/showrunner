package telemetry

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel"
)

// tracerName is the instrumentation scope of the spans this package starts.
const tracerName = "github.com/ncolesummers/showrunner/internal/platform/telemetry"

// errExited is the exception for a job that ended its goroutine.
var errExited = errors.New("job exited without returning")

// RunJob runs one run of a scheduled job as a unit of work. It starts the
// entry span, named event, sets the contract fields from ADR 2, and returns
// job's error. A non-nil error is an outcome of error: wrap it with Classify
// to give it an error.type. Its message goes on the exception event, so it
// must hold no secret, token, or personal data.
//
// RunJob records a panic as an error with a fixed message, ends the span, and
// panics again with the same value. Whether the process survives is the
// caller's decision. The span is not ended by a bare defer, because the SDK's
// End could then copy the panic value, which can hold anything, onto the span.
func RunJob(ctx context.Context, event string, job func(context.Context) error) error {
	ctx, span := otel.Tracer(tracerName).Start(ctx, event)
	begin(span, event)
	returned := false
	defer func() {
		v := recover()
		switch {
		case v != nil:
			fail(span, errPanic)
		case !returned:
			// runtime.Goexit: no return and no panic.
			fail(span, errExited)
		}
		span.End()
		if v != nil {
			panic(v)
		}
	}()

	err := job(ctx)
	returned = true
	if err != nil {
		fail(span, err)
	} else {
		succeed(span)
	}
	return err
}
