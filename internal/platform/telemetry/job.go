package telemetry

import (
	"context"

	"go.opentelemetry.io/otel"
)

// tracerName is the instrumentation scope of the spans this package starts.
const tracerName = "github.com/ncolesummers/showrunner/internal/platform/telemetry"

// RunJob runs one run of a scheduled job as a unit of work. It starts the
// entry span, named event, sets the contract fields from ADR 2, and returns
// job's error. A non-nil error is an outcome of error: wrap it with Classify
// to give it an error.type.
//
// RunJob records a panic as an error with a fixed message, ends the span, and
// panics again with the same value. Whether the process survives is the
// caller's decision. The span is not ended by a bare defer, because the SDK's
// End would then copy the panic value, which can hold anything, onto the span.
func RunJob(ctx context.Context, event string, job func(context.Context) error) error {
	ctx, span := otel.Tracer(tracerName).Start(ctx, event)
	begin(span, event)
	defer func() {
		if v := recover(); v != nil {
			fail(span, errPanic)
			span.End()
			panic(v)
		}
		span.End()
	}()

	err := job(ctx)
	if err != nil {
		fail(span, err)
	} else {
		succeed(span)
	}
	return err
}
