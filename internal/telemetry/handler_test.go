package telemetry

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

var errTransportFailed = errors.New(
	`get "https://vatusa.example.com/facility/ZAU?apikey=err-secret&t=1": dial tcp: refused`,
)

func TestMultiHandlerFansOutWithAttrsAndGroups(t *testing.T) {
	var first, second bytes.Buffer

	handler := newMultiHandler(
		slog.NewTextHandler(&first, nil),
		slog.NewTextHandler(&second, nil),
	)

	slog.New(handler).With("svc", "roster").WithGroup("run").Info("hello", "count", 2)

	for name, got := range map[string]string{"first": first.String(), "second": second.String()} {
		for _, want := range []string{"msg=hello", "svc=roster", "run.count=2"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s handler output %q missing %q", name, got, want)
			}
		}
	}
}

func TestMultiHandlerEnabledWhenAnyHandlerAcceptsLevel(t *testing.T) {
	var debugOut, infoOut bytes.Buffer

	handler := newMultiHandler(
		slog.NewTextHandler(&debugOut, &slog.HandlerOptions{Level: slog.LevelDebug}),
		slog.NewTextHandler(&infoOut, &slog.HandlerOptions{Level: slog.LevelInfo}),
	)

	if !handler.Enabled(context.Background(), slog.LevelDebug) {
		t.Fatal("Enabled(debug) = false, want true when any handler accepts it")
	}

	slog.New(handler).Debug("debug line")

	if !strings.Contains(debugOut.String(), "debug line") {
		t.Errorf("debug handler output %q missing the record", debugOut.String())
	}

	if strings.Contains(infoOut.String(), "debug line") {
		t.Errorf("info handler output %q must not receive the debug record", infoOut.String())
	}
}

func TestMultiHandlerRedactsAPIKey(t *testing.T) {
	var out bytes.Buffer

	handler := newMultiHandler(slog.NewTextHandler(&out, nil))

	slog.New(handler).
		With("bound", "https://vatusa.example.com/facility/ZAU?apikey=bound-secret").
		WithGroup("run").
		Error("request failed",
			"url", "https://vatusa.example.com/facility/ZAU?apikey=attr-secret&t=1",
			"error", errTransportFailed,
			slog.Group("nested", "url", "apikey=group-secret&t=1"),
		)

	got := out.String()

	for _, leaked := range []string{"bound-secret", "attr-secret", "err-secret", "group-secret"} {
		if strings.Contains(got, leaked) {
			t.Errorf("log output leaked %q: %s", leaked, got)
		}
	}

	if count := strings.Count(got, "apikey=REDACTED"); count != 4 {
		t.Errorf("log output = %s, want 4 redacted apikey values, got %d", got, count)
	}
}
