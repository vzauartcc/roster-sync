package telemetry

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
)

type collector struct {
	mu       sync.Mutex
	payloads map[string][]byte
}

func newCollector() *collector {
	return &collector{payloads: make(map[string][]byte)}
}

func (c *collector) ServeHTTP(writer http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		http.Error(writer, err.Error(), http.StatusInternalServerError)

		return
	}

	c.mu.Lock()
	c.payloads[req.URL.Path] = append(c.payloads[req.URL.Path], body...)
	c.mu.Unlock()

	writer.Header().Set("Content-Type", "application/x-protobuf")
	writer.WriteHeader(http.StatusOK)
}

func (c *collector) payload(path string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.payloads[path]
}

func TestExportReachesCollectorWithTraceCorrelation(t *testing.T) {
	collector := newCollector()

	server := httptest.NewServer(collector)
	defer server.Close()

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", server.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")

	shutdown, err := Init(context.Background(), Options{
		ServiceName:        testServiceName,
		ResourceAttributes: "deployment.environment=" + testEnvironment,
	})
	if err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	ctx, span := Tracer(testServiceName).Start(context.Background(), "sync-run")
	logger := slog.New(NewFanoutHandler(testServiceName))
	logger.InfoContext(ctx, "roster sync complete", "added", 3)
	span.End()

	err = shutdown(context.Background())
	if err != nil {
		t.Fatalf("shutdown() error = %v", err)
	}

	traces := collector.payload("/v1/traces")
	if len(traces) == 0 {
		t.Fatal("no spans exported to /v1/traces")
	}

	if !bytes.Contains(traces, []byte(testServiceName)) {
		t.Error("exported spans do not carry the service name resource attribute")
	}

	if !bytes.Contains(traces, []byte(testEnvironment)) {
		t.Error("exported spans do not carry the deployment environment resource attribute")
	}

	logs := collector.payload("/v1/logs")
	if len(logs) == 0 {
		t.Fatal("no logs exported to /v1/logs")
	}

	if !bytes.Contains(logs, []byte("roster sync complete")) {
		t.Error("exported logs are missing the log message body")
	}

	traceID := span.SpanContext().TraceID()
	if !bytes.Contains(logs, traceID[:]) {
		t.Error("exported log record does not carry the span trace ID")
	}
}

func TestUnreachableEndpointDoesNotBlockStartupOrShutdown(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	endpoint := server.URL

	server.Close()

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", endpoint)
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")

	shutdown, err := Init(context.Background(), Options{ServiceName: testServiceName})
	if err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	ctx, span := Tracer(testServiceName).Start(context.Background(), "sync-run")
	slog.New(NewFanoutHandler(testServiceName)).InfoContext(ctx, "sync still runs")
	span.End()

	start := time.Now()

	err = shutdown(context.Background())
	if err != nil {
		t.Logf("shutdown() error (expected, ignored by callers) = %v", err)
	}

	if elapsed := time.Since(start); elapsed > shutdownTimeout+2*time.Second {
		t.Errorf("shutdown took %s, want <= %s", elapsed, shutdownTimeout+2*time.Second)
	}
}

func TestShutdownIsBoundedWhenCollectorHangs(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		select {
		case <-release:
		case <-req.Context().Done():
		}
	}))

	defer func() {
		close(release)
		server.Close()
	}()

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", server.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")

	shutdown, err := Init(context.Background(), Options{ServiceName: testServiceName})
	if err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	ctx, span := Tracer(testServiceName).Start(context.Background(), "sync-run")
	slog.New(NewFanoutHandler(testServiceName)).InfoContext(ctx, "sync still runs")
	span.End()

	start := time.Now()

	err = shutdown(context.Background())
	if err != nil {
		t.Logf("shutdown() error (expected, ignored by callers) = %v", err)
	}

	if elapsed := time.Since(start); elapsed > shutdownTimeout+2*time.Second {
		t.Errorf("shutdown took %s, want <= %s", elapsed, shutdownTimeout+2*time.Second)
	}
}

func TestExportErrorHandlerDoesNotFanOut(t *testing.T) {
	var captured bytes.Buffer

	previous := slog.Default()

	slog.SetDefault(slog.New(slog.NewTextHandler(&captured, nil)))

	t.Cleanup(func() {
		slog.SetDefault(previous)
	})

	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", server.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")

	shutdown, err := Init(context.Background(), Options{ServiceName: testServiceName})
	if err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	otel.GetErrorHandler().Handle(context.Canceled)

	if captured.Len() != 0 {
		t.Errorf("export error reached the global slog handler: %q", captured.String())
	}

	err = shutdown(context.Background())
	if err != nil {
		t.Fatalf("shutdown() error = %v", err)
	}
}
