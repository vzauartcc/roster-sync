package config

import (
	"context"
	"testing"
)

func TestLoadParsesEnvironment(t *testing.T) {
	t.Setenv("ZAU_API_KEY", "zau-key")
	t.Setenv("ZAU_API_URL", "https://zau.example.com")
	t.Setenv("VATUSA_API_KEY", "vat-key")
	t.Setenv("VATUSA_API_URL", "https://vatusa.example.com")
	t.Setenv("LOCAL_DEV_ENVIRONMENT", "true")
	t.Setenv("APP_VERSION", "v1.2.3")
	t.Setenv("OTEL_SDK_DISABLED", "TRUE")
	t.Setenv("OTEL_SERVICE_NAME", "zau-roster-sync")
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "deployment.environment=production")

	cfg := Load(context.Background())

	if cfg.ZauAPIKey != "zau-key" || cfg.ZauAPIURL != "https://zau.example.com" {
		t.Errorf("unexpected ZAU config: %+v", cfg)
	}

	if cfg.VatusaAPIKey != "vat-key" || cfg.VatusaAPIURL != "https://vatusa.example.com" {
		t.Errorf("unexpected VATUSA config: %+v", cfg)
	}

	if cfg.LocalDevEnv != "true" {
		t.Errorf("unexpected local dev env: %q", cfg.LocalDevEnv)
	}

	if cfg.AppVersion != "v1.2.3" {
		t.Errorf("unexpected app version: %q", cfg.AppVersion)
	}

	if !cfg.Telemetry.SDKDisabled {
		t.Error("expected OTEL_SDK_DISABLED=TRUE to parse as enabled")
	}

	if cfg.Telemetry.ServiceName != "zau-roster-sync" {
		t.Errorf("unexpected telemetry service name: %q", cfg.Telemetry.ServiceName)
	}

	if cfg.Telemetry.ResourceAttributes != "deployment.environment=production" {
		t.Errorf("unexpected telemetry resource attributes: %q", cfg.Telemetry.ResourceAttributes)
	}
}

func TestLoadDefaultsTelemetryOff(t *testing.T) {
	t.Setenv("ZAU_API_KEY", "zau-key")
	t.Setenv("ZAU_API_URL", "https://zau.example.com")
	t.Setenv("VATUSA_API_KEY", "vat-key")
	t.Setenv("VATUSA_API_URL", "https://vatusa.example.com")

	cfg := Load(context.Background())

	if cfg.Telemetry.SDKDisabled {
		t.Error("expected telemetry enabled when OTEL_SDK_DISABLED is unset")
	}

	if cfg.Telemetry.ServiceName != "" {
		t.Errorf("unexpected default telemetry service name: %q", cfg.Telemetry.ServiceName)
	}
}
