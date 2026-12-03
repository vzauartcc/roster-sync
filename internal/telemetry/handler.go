package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"regexp"

	"go.opentelemetry.io/contrib/bridges/otelslog"
)

// apiKeyPattern matches the VATUSA apikey query parameter inside log messages and
// attribute values, including text from *url.Error values.
var apiKeyPattern = regexp.MustCompile(`(?i)(apikey=)[^&\s"']+`)

func redactSecrets(text string) string {
	return apiKeyPattern.ReplaceAllString(text, "${1}REDACTED")
}

func redactAttr(attr slog.Attr) slog.Attr {
	attr.Value = attr.Value.Resolve()

	switch attr.Value.Kind() {
	case slog.KindString:
		return slog.String(attr.Key, redactSecrets(attr.Value.String()))
	case slog.KindGroup:
		group := attr.Value.Group()
		clean := make([]any, 0, len(group))

		for _, nested := range group {
			clean = append(clean, redactAttr(nested))
		}

		return slog.Group(attr.Key, clean...)
	case slog.KindAny:
		err, ok := attr.Value.Any().(error)
		if !ok {
			return attr
		}

		return slog.String(attr.Key, redactSecrets(err.Error()))
	default:
		return attr
	}
}

func redactRecord(record slog.Record) slog.Record {
	clean := slog.NewRecord(record.Time, record.Level, redactSecrets(record.Message), record.PC)

	record.Attrs(func(attr slog.Attr) bool {
		clean.AddAttrs(redactAttr(attr))

		return true
	})

	return clean
}

type multiHandler struct {
	handlers []slog.Handler
}

func newMultiHandler(handlers ...slog.Handler) *multiHandler {
	return &multiHandler{handlers: handlers}
}

func NewFanoutHandler(serviceName string) slog.Handler {
	return newMultiHandler(
		slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}),
		otelslog.NewHandler(serviceName),
	)
}

func (h *multiHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, handler := range h.handlers {
		if handler.Enabled(ctx, level) {
			return true
		}
	}

	return false
}

func (h *multiHandler) Handle(ctx context.Context, record slog.Record) error {
	record = redactRecord(record)

	var errs []error

	for _, handler := range h.handlers {
		if !handler.Enabled(ctx, record.Level) {
			continue
		}

		err := handler.Handle(ctx, record)
		if err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

func (h *multiHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clean := make([]slog.Attr, len(attrs))
	for i, attr := range attrs {
		clean[i] = redactAttr(attr)
	}

	newHandlers := make([]slog.Handler, len(h.handlers))
	for i, handler := range h.handlers {
		newHandlers[i] = handler.WithAttrs(clean)
	}

	return newMultiHandler(newHandlers...)
}

func (h *multiHandler) WithGroup(name string) slog.Handler {
	newHandlers := make([]slog.Handler, len(h.handlers))
	for i, handler := range h.handlers {
		newHandlers[i] = handler.WithGroup(name)
	}

	return newMultiHandler(newHandlers...)
}
