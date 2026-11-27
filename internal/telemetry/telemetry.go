package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// ServiceName identifies this service in every exported signal.
const ServiceName = "zau-roster-sync"

const (
	// batchTimeout bounds how long a record waits in the queue before export.
	batchTimeout = 5 * time.Second
	// exportTimeout bounds a single OTLP export request.
	exportTimeout = 10 * time.Second
	// retryInitialInterval is the wait after the first failed export.
	retryInitialInterval = time.Second
	// retryMaxInterval caps the backoff between retries.
	retryMaxInterval = 10 * time.Second
	// retryMaxElapsedTime caps the total retry window so a batch is dropped
	// instead of retrying forever against an unreachable endpoint.
	retryMaxElapsedTime = 30 * time.Second
	// maxQueueSize is the bounded batch queue length.
	maxQueueSize = 2048
	// maxExportBatchSize is the largest single export payload.
	maxExportBatchSize = 512
	// shutdownTimeout bounds the provider flush so termination stays inside the
	// 30s grace period.
	shutdownTimeout = 5 * time.Second
)

// Init initializes OpenTelemetry tracer and logger providers.
// The returned shutdown function flushes buffered telemetry within
// shutdownTimeout and no-ops when OTEL_SDK_DISABLED=true.
func Init(ctx context.Context, serviceName string) (func(context.Context) error, error) {
	if strings.EqualFold(os.Getenv("OTEL_SDK_DISABLED"), "true") {
		return func(context.Context) error { return nil }, nil
	}

	res, err := resource.New(ctx,
		resource.WithAttributes(standardResourceAttributes(serviceName)...),
	)
	if err != nil {
		return nil, err
	}

	// Exporters read the standard OTEL_* environment variables on their own.
	traceExporter, err := otlptracehttp.New(ctx,
		otlptracehttp.WithTimeout(exportTimeout),
		otlptracehttp.WithRetry(otlptracehttp.RetryConfig{
			Enabled:         true,
			InitialInterval: retryInitialInterval,
			MaxInterval:     retryMaxInterval,
			MaxElapsedTime:  retryMaxElapsedTime,
		}),
	)
	if err != nil {
		return nil, err
	}

	logExporter, err := otlploghttp.New(ctx,
		otlploghttp.WithTimeout(exportTimeout),
		otlploghttp.WithRetry(otlploghttp.RetryConfig{
			Enabled:         true,
			InitialInterval: retryInitialInterval,
			MaxInterval:     retryMaxInterval,
			MaxElapsedTime:  retryMaxElapsedTime,
		}),
	)
	if err != nil {
		return nil, err
	}

	// Batch processors are non-blocking: a full queue drops records instead of
	// stalling the sync run.
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
		sdktrace.WithBatcher(traceExporter,
			sdktrace.WithBatchTimeout(batchTimeout),
			sdktrace.WithMaxExportBatchSize(maxExportBatchSize),
			sdktrace.WithMaxQueueSize(maxQueueSize),
			sdktrace.WithExportTimeout(exportTimeout),
		),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.AlwaysSample())),
	)

	loggerProvider := sdklog.NewLoggerProvider(
		sdklog.WithResource(res),
		sdklog.WithProcessor(sdklog.NewBatchProcessor(logExporter,
			sdklog.WithExportTimeout(exportTimeout),
			sdklog.WithExportMaxBatchSize(maxExportBatchSize),
			sdklog.WithMaxQueueSize(maxQueueSize),
		)),
	)

	// Export failures and queue drops are reported on stdout so an outage is
	// visible in container logs.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		slog.Error("telemetry export error", "error", err)
	}))

	otel.SetTracerProvider(tracerProvider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	otel.SetLoggerProvider(loggerProvider)

	return func(ctx context.Context) error {
		shutdownCtx, cancel := context.WithTimeout(ctx, shutdownTimeout)
		defer cancel()

		return errors.Join(
			tracerProvider.Shutdown(shutdownCtx),
			loggerProvider.Shutdown(shutdownCtx),
		)
	}, nil
}

// Tracer returns the tracer for this service.
func Tracer() oteltrace.Tracer {
	return otel.Tracer(ServiceName)
}
