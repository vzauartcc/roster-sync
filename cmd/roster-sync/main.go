package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/vzauartcc/roster-sync/internal/config"
	rostersync "github.com/vzauartcc/roster-sync/internal/sync"
	"github.com/vzauartcc/roster-sync/internal/telemetry"
	"github.com/vzauartcc/roster-sync/internal/vatusa"
	"github.com/vzauartcc/roster-sync/internal/zau"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

const (
	syncSchedule = "*/10 * * * *"
	runTimeout   = 5 * time.Minute
)

func main() {
	// Initialize telemetry early so every log line and span is exported.
	ctx := context.Background()

	shutdown, err := telemetry.Init(ctx, telemetry.ServiceName)
	if err != nil {
		slog.ErrorContext(ctx, "failed to initialize telemetry, continuing without it", "error", err)

		shutdown = func(context.Context) error { return nil }
	}

	// Set up fan-out handler (stdout + OTLP)
	slog.SetDefault(slog.New(telemetry.NewFanoutHandler(telemetry.ServiceName)))

	cfg := config.Load()

	slog.InfoContext(ctx, "roster-sync starting")

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	loc, err := time.LoadLocation("America/Chicago")
	if err != nil {
		fatal("failed to load timezone", err, shutdown)
	}

	vatusaClient := vatusa.NewClient(cfg.VatusaAPIURL, cfg.VatusaAPIKey, nil)
	zauClient := zau.NewClient(cfg.ZauAPIURL, cfg.ZauAPIKey, nil)

	var runMutex sync.Mutex

	run := func() {
		runMutex.Lock()
		defer runMutex.Unlock()

		runCtx, runCancel := context.WithTimeout(ctx, runTimeout)
		defer runCancel()

		// Start root span for the sync run
		runCtx, runSpan := telemetry.Tracer().Start(runCtx, "roster-sync.run")
		defer runSpan.End()

		result, err := rostersync.Run(runCtx, vatusaClient, zauClient, time.Now())
		if err != nil {
			slog.ErrorContext(runCtx, "roster sync failed", "error", err)

			runSpan.RecordError(err)
			runSpan.SetStatus(codes.Error, err.Error())

			return
		}

		runSpan.SetAttributes(resultAttributes(result)...)
		runSpan.SetStatus(codes.Ok, "")

		logCounts(runCtx, result)
	}

	runner := cron.New(
		cron.WithChain(cron.Recover(cronLogger{})),
		cron.WithLocation(loc),
	)

	_, err = runner.AddFunc(syncSchedule, run)
	if err != nil {
		fatal("failed to schedule roster sync", err, shutdown)
	}

	runner.Start()

	if cfg.LocalDevEnv != "" {
		slog.InfoContext(ctx, "invoked from script, running initial sync")

		zauClient = zau.NewClient("https://devapi.zauartcc.org", cfg.ZauAPIKey, nil)

		go run()
	} else {
		slog.InfoContext(ctx, "sleeping until next run")
	}

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, os.Interrupt)

	<-sigs

	slog.InfoContext(ctx, "roster-sync shutting down")

	cancel()

	stopCtx := runner.Stop()

	<-stopCtx.Done()

	flushTelemetry(shutdown)

	slog.InfoContext(ctx, "bye")
}

// fatal logs, flushes buffered telemetry and exits. It is the only exit path
// that flushes, so buffered spans are not lost on a startup failure.
func fatal(msg string, err error, shutdown func(context.Context) error) {
	slog.Error(msg, "error", err)

	flushTelemetry(shutdown)

	os.Exit(1)
}

// flushTelemetry shuts the providers down, ignoring flush errors: telemetry
// must never delay or fail termination. Init bounds the flush itself.
func flushTelemetry(shutdown func(context.Context) error) {
	if shutdown == nil {
		return
	}

	err := shutdown(context.Background())
	if err != nil {
		slog.Error("telemetry shutdown failed", "error", err)
	}
}

// resultAttributes describes a completed sync run on the root span. Keys use
// dotted lowercase names to stay consistent with the OTel semantic conventions.
func resultAttributes(result rostersync.Result) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.Int64("sync.added", int64(result.Added)),
		attribute.Int64("sync.made_member", int64(result.MadeMember)),
		attribute.Int64("sync.made_visitor", int64(result.MadeVisitor)),
		attribute.Int64("sync.updated_core", int64(result.UpdatedCore)),
		attribute.Int64("sync.updated_rating", int64(result.UpdatedRating)),
		attribute.Int64("sync.updated_roles", int64(result.UpdatedRoles)),
		attribute.Int64("sync.removed_member", int64(result.RemovedMember)),
		attribute.Int64("sync.certs_removed", int64(result.CertsRemoved)),
		attribute.Int64("sync.ace_grants", int64(result.ACEGrants)),
		attribute.String("sync.source", "vatusa-zau"),
	}
}

func logCounts(ctx context.Context, result rostersync.Result) {
	attrs := make([]any, 0, 8)

	if result.Added > 0 {
		attrs = append(attrs, "added", result.Added)
	}

	if result.MadeMember > 0 {
		attrs = append(attrs, "madeMember", result.MadeMember)
	}

	if result.MadeVisitor > 0 {
		attrs = append(attrs, "madeVisitor", result.MadeVisitor)
	}

	if result.UpdatedCore > 0 {
		attrs = append(attrs, "updatedCore", result.UpdatedCore)
	}

	if result.UpdatedRating > 0 {
		attrs = append(attrs, "updatedRating", result.UpdatedRating)
	}

	if result.UpdatedRoles > 0 {
		attrs = append(attrs, "updatedRoles", result.UpdatedRoles)
	}

	if result.RemovedMember > 0 {
		attrs = append(attrs, "removedMember", result.RemovedMember)
	}

	if result.CertsRemoved > 0 {
		attrs = append(attrs, "certsRemoved", result.CertsRemoved)
	}

	if result.ACEGrants > 0 {
		attrs = append(attrs, "aceGrants", result.ACEGrants)
	}

	if len(attrs) == 0 {
		return
	}

	slog.InfoContext(ctx, "roster sync complete", attrs...)
}

type cronLogger struct{}

func (cronLogger) Info(msg string, keysAndValues ...any) {
	slog.Info(msg, keysAndValues...)
}

func (cronLogger) Error(err error, msg string, keysAndValues ...any) {
	slog.Error(msg, append(keysAndValues, "error", err)...)
}
