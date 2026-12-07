package telemetry

import (
	"errors"
	"strings"

	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/ncolesummers/showrunner/internal/platform/telemetry/wideevent"
)

// ErrorType is a class of failure, the value of error.type on a wide event
// whose outcome is error. ADR 2 asks for a short, stable, snake_case class
// from a list the project owns. This is the list: add a class here when code
// first reports it.
type ErrorType string

// The error classes.
const (
	// ErrorPanic is a unit of work that panicked.
	ErrorPanic ErrorType = "panic"
	// ErrorAborted is a handler that stopped itself with http.ErrAbortHandler.
	// It is its own class, so an SLI can leave out an abort that only means
	// the client went away.
	ErrorAborted ErrorType = "aborted"
	// ErrorUnclassified is a failure that nothing gave a class with Classify.
	ErrorUnclassified ErrorType = "unclassified"
)

// errPanic stands in for a panic on the span. A panic value can hold
// anything, and the exporter does not filter an event's attributes, so the
// value goes to the log and the span gets this fixed message.
var errPanic = Classify(ErrorPanic, errors.New("panic"))

type classified struct {
	class ErrorType
	cause error
}

func (c *classified) Error() string { return c.cause.Error() }
func (c *classified) Unwrap() error { return c.cause }

// Classify returns err with class as its error.type. The message is still
// err's, and it goes on the wide event's exception event, so it must hold no
// secret, token, or personal data. Classify returns nil when err is nil.
func Classify(class ErrorType, err error) error {
	if err == nil {
		return nil
	}
	return &classified{class: class, cause: err}
}

// classOf returns the outermost class in err's chain.
func classOf(err error) ErrorType {
	if c, ok := errors.AsType[*classified](err); ok {
		return c.class
	}
	return ErrorUnclassified
}

// begin sets the fields known at the start of a unit of work. An event is
// named <subsystem>.<verb>_<object>, so the name gives the subsystem.
func begin(span trace.Span, event string) {
	subsystem, _, _ := strings.Cut(event, ".")
	span.SetAttributes(
		wideevent.ShowrunnerEventNameKey.String(event),
		wideevent.ShowrunnerSubsystemKey.String(subsystem),
	)
}

// succeed records that the unit of work ended without a failure of ours.
func succeed(span trace.Span) {
	span.SetAttributes(wideevent.ShowrunnerOutcomeOk)
}

// fail records that the unit of work failed with err. The message goes on an
// exception event and not on the status description, because otelhttp sets
// the status again on a 5xx and drops the description. The event carries no
// exception.type: RecordError would fill it with a Go type name, which for a
// classified error is this package's unexported wrapper.
func fail(span trace.Span, err error) {
	span.SetAttributes(
		wideevent.ShowrunnerOutcomeError,
		semconv.ErrorTypeKey.String(string(classOf(err))),
	)
	span.AddEvent(semconv.ExceptionEventName, trace.WithAttributes(semconv.ExceptionMessage(err.Error())))
	span.SetStatus(codes.Error, "")
}
