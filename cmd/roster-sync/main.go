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
)

const (
	syncSchedule = "*/10 * * * *"
	runTimeout   = 5 * time.Minute
)

func main() {
	// Initialize telemetry early
	shutdown, err := telemetry.Init(context.Background(), "zau-roster-sync")
	if err != nil {
		slog.Error("failed to initialize telemetry", "error", err)
		os.Exit(1)
	}
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		err := shutdown(shutdownCtx)
		if err != nil {
			slog.Error("telemetry shutdown failed", "error", err)
		}
	}()

	// Set up fan-out handler (stdout + OTLP)
	slog.SetDefault(slog.New(telemetry.NewFanoutHandler("zau-roster-sync")))

	cfg := config.Load()

	slog.InfoContext(context.Background(), "roster-sync starting")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	loc, err := time.LoadLocation("America/Chicago")
	if err != nil {
		fatal("failed to load timezone", err)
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
		_, runSpan := telemetry.Tracer().Start(runCtx, "roster-sync.run")
		defer runSpan.End()

		result, err := rostersync.Run(runCtx, vatusaClient, zauClient, time.Now())
		if err != nil {
			slog.ErrorContext(runCtx, "roster sync failed", "error", err)
			runSpan.SetAttributes(attribute.String("error", err.Error()))

			return
		}

		logCounts(runCtx, result)
	}

	runner := cron.New(
		cron.WithChain(cron.Recover(cronLogger{})),
		cron.WithLocation(loc),
	)

	_, err = runner.AddFunc(syncSchedule, run)
	if err != nil {
		fatal("failed to schedule roster sync", err)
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

	slog.InfoContext(ctx, "bye")
}

func fatal(msg string, err error) {
	slog.Error(msg, "error", err)
	os.Exit(1)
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
