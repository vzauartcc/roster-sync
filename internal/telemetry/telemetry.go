package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"os"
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

const DefaultServiceName = "zau-roster-sync"

const (
	batchTimeout         = 5 * time.Second
	exportTimeout        = 10 * time.Second
	retryInitialInterval = time.Second
	retryMaxInterval     = 10 * time.Second
	retryMaxElapsedTime  = 30 * time.Second
	maxQueueSize         = 2048
	maxExportBatchSize   = 512
	shutdownTimeout      = 5 * time.Second
)

// Options holds the telemetry settings; the SDK reads the OTLP exporter vars itself.
type Options struct {
	ServiceName           string
	SDKDisabled           bool
	DeploymentEnvironment string
	ResourceAttributes    map[string]string
	AppVersion            string
}

func Init(ctx context.Context, opts Options) (func(context.Context) error, error) {
	if opts.SDKDisabled {
		return func(context.Context) error { return nil }, nil
	}

	res, resourceErr := resource.New(ctx,
		resource.WithTelemetrySDK(),
		resource.WithAttributes(standardResourceAttributes(opts)...),
	)
	if resourceErr != nil {
		slog.Warn("failed to build telemetry resource; using config attributes only", "error", resourceErr)

		res = resource.NewSchemaless(standardResourceAttributes(opts)...)
	}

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

	// Use stdout only; the global handler would enqueue another OTel log on
	// every failed export.
	diagnostics := slog.New(slog.NewTextHandler(os.Stdout, nil))

	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		diagnostics.Error("telemetry export error", "error", err)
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

func Tracer(serviceName string) oteltrace.Tracer {
	return otel.Tracer(serviceName)
}
