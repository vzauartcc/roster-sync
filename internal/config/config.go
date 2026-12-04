package config

import (
	"context"
	"log/slog"
	"os"

	"github.com/caarlos0/env/v11"
)

type Config struct {
	ZauAPIKey string `env:"ZAU_API_KEY,notEmpty"`
	ZauAPIURL string `env:"ZAU_API_URL,notEmpty"`

	VatusaAPIKey string `env:"VATUSA_API_KEY,notEmpty"`
	VatusaAPIURL string `env:"VATUSA_API_URL,notEmpty"`

	LocalDevEnv string `env:"LOCAL_DEV_ENVIRONMENT"`

	AppVersion string `env:"APP_VERSION"`

	Telemetry Telemetry
}

// Telemetry holds OTel vars read by the app; the SDK reads OTLP exporter vars itself.
type Telemetry struct {
	SDKDisabled        bool   `env:"OTEL_SDK_DISABLED"`
	ServiceName        string `env:"OTEL_SERVICE_NAME"`
	ResourceAttributes string `env:"OTEL_RESOURCE_ATTRIBUTES"`
}

func Load(ctx context.Context) *Config {
	cfg := &Config{}

	err := env.Parse(cfg)
	if err != nil {
		slog.ErrorContext(ctx, "failed to parse environment variables", "error", err)
		os.Exit(1)
	}

	return cfg
}
