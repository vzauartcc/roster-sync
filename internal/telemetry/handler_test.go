package telemetry

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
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
