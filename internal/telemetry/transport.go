package telemetry

import (
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// TransportWrapper wraps an http.RoundTripper to add OTel client spans
// without injecting trace context headers (for third-party APIs that
// manage their own tracing headers).
type TransportWrapper struct {
	base http.RoundTripper
}

// NewTransportWrapper returns a transport that creates client spans
// for observability but does NOT inject traceparent headers.
func NewTransportWrapper(base http.RoundTripper) *TransportWrapper {
	if base == nil {
		base = http.DefaultTransport
	}

	return &TransportWrapper{base: base}
}

func (t *TransportWrapper) RoundTrip(req *http.Request) (*http.Response, error) {
	tracer := otel.Tracer("zau-roster-sync")

	// Create a client span without injecting trace context
	ctx, span := tracer.Start(
		req.Context(),
		"HTTP "+req.Method,
		oteltrace.WithAttributes(
			semconv.HTTPRequestMethodKey.String(req.Method),
			semconv.URLFull(req.URL.String()),
			semconv.NetworkProtocolName("http"),
			semconv.NetworkProtocolVersion(req.Proto),
		),
		oteltrace.WithSpanKind(oteltrace.SpanKindClient),
	)
	defer span.End()

	// Deliberately do not inject trace headers; third-party APIs may manage
	// their own traceparent headers.

	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		span.RecordError(err)
		span.SetAttributes(semconv.HTTPResponseStatusCode(0))

		return nil, err
	}

	span.SetAttributes(semconv.HTTPResponseStatusCode(resp.StatusCode))

	if resp.StatusCode >= 400 {
		span.SetAttributes(attribute.String("http.error", http.StatusText(resp.StatusCode)))
	}

	return resp, nil
}
