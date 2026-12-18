package config

import (
	"context"
	"strings"
	"testing"
)

func setRequired(t *testing.T) {
	t.Helper()

	t.Setenv("ZAU_API_KEY", "zau-key")
	t.Setenv("ZAU_API_URL", "https://zau.example.com")
	t.Setenv("VATUSA_API_KEY", "vat-key")
	t.Setenv("VATUSA_API_URL", "https://vatusa.example.com")
	t.Setenv(nodeNameEnvKey, "")
}

func TestParseParsesEnvironment(t *testing.T) {
	setRequired(t)

	t.Setenv("LOCAL_DEV_ENVIRONMENT", "true")
	t.Setenv("APP_VERSION", "v1.2.3")
	t.Setenv("OTEL_SDK_DISABLED", "TRUE")
	t.Setenv("OTEL_SERVICE_NAME", "zau-roster-sync")
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "deployment.environment=production,service.namespace=zau")

	cfg, err := Parse()
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	if cfg.ZauAPIKey != "zau-key" || cfg.ZauAPIURL != "https://zau.example.com" {
		t.Errorf("unexpected ZAU config: %+v", cfg)
	}

	if cfg.VatusaAPIKey != "vat-key" || cfg.VatusaAPIURL != "https://vatusa.example.com" {
		t.Errorf("unexpected VATUSA config: %+v", cfg)
	}

	if !cfg.LocalDevEnv {
		t.Error("expected LOCAL_DEV_ENVIRONMENT=true to parse as enabled")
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

	want := map[string]string{
		"deployment.environment": "production",
		"service.namespace":      "zau",
	}

	if len(cfg.Telemetry.ResourceAttributes) != len(want) {
		t.Fatalf("got %d resource attributes, want %d", len(cfg.Telemetry.ResourceAttributes), len(want))
	}

	for key, value := range want {
		if got := cfg.Telemetry.ResourceAttributes[key]; got != value {
			t.Errorf("resource attribute %q = %q, want %q", key, got, value)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	setRequired(t)

	cfg := Load(context.Background())

	if cfg.LocalDevEnv {
		t.Error("expected local dev disabled when LOCAL_DEV_ENVIRONMENT is unset")
	}

	if cfg.Telemetry.SDKDisabled {
		t.Error("expected telemetry enabled when OTEL_SDK_DISABLED is unset")
	}

	if cfg.Telemetry.ServiceName != "" {
		t.Errorf("unexpected default telemetry service name: %q", cfg.Telemetry.ServiceName)
	}

	if len(cfg.Telemetry.ResourceAttributes) != 0 {
		t.Errorf("unexpected default resource attributes: %v", cfg.Telemetry.ResourceAttributes)
	}
}

func TestParseReportsMissingRequiredVars(t *testing.T) {
	setRequired(t)

	t.Setenv("VATUSA_API_URL", "")

	_, err := Parse()
	if err == nil {
		t.Fatal("Parse() error = nil, want error for empty VATUSA_API_URL")
	}

	if !strings.Contains(err.Error(), "VATUSA_API_URL") {
		t.Errorf("Parse() error = %v, want it to name VATUSA_API_URL", err)
	}
}

func TestParseIgnoresMalformedResourceAttributes(t *testing.T) {
	setRequired(t)

	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "novalue,deployment.environment=ignored,=,")

	cfg, err := Parse()
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	if len(cfg.Telemetry.ResourceAttributes) != 1 {
		t.Fatalf("got %v, want only the well-formed pair", cfg.Telemetry.ResourceAttributes)
	}

	if got := cfg.Telemetry.ResourceAttributes["deployment.environment"]; got != "ignored" {
		t.Errorf("deployment.environment = %q, want %q", got, "ignored")
	}
}

func TestParseStampsNodeName(t *testing.T) {
	setRequired(t)

	t.Setenv("K8S_NODE_NAME", " node-a ")
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "deployment.environment=production")

	cfg, err := Parse()
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	if got := cfg.Telemetry.ResourceAttributes["k8s.node.name"]; got != "node-a" {
		t.Errorf("k8s.node.name = %q, want %q", got, "node-a")
	}
}

func TestParseStampsNodeNameOnEmptyAttributes(t *testing.T) {
	setRequired(t)

	t.Setenv("K8S_NODE_NAME", "node-a")

	cfg, err := Parse()
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	if got := cfg.Telemetry.ResourceAttributes["k8s.node.name"]; got != "node-a" {
		t.Errorf("k8s.node.name = %q, want %q", got, "node-a")
	}
}

func TestParseKeepsExplicitNodeName(t *testing.T) {
	setRequired(t)

	t.Setenv("K8S_NODE_NAME", "node-a")
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "k8s.node.name=pinned")

	cfg, err := Parse()
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	if got := cfg.Telemetry.ResourceAttributes["k8s.node.name"]; got != "pinned" {
		t.Errorf("k8s.node.name = %q, want %q", got, "pinned")
	}
}

func TestDeploymentEnvironment(t *testing.T) {
	tests := []struct {
		name string
		dev  bool
		raw  string
		want string
	}{
		{"default", false, "", productionEnvironment},
		{"legacy key", false, "deployment.environment=staging", "staging"},
		{"standard key", false, "deployment.environment.name=staging,service.namespace=zau", "staging"},
		{
			"legacy key consulted first",
			false,
			"deployment.environment.name=staging,deployment.environment=production",
			"production",
		},
		{"other keys only", false, "service.name=other", productionEnvironment},
		{"url encoded", false, "deployment.environment=prod%2Fus", "prod/us"},
		{"local dev", true, "deployment.environment=production", developmentEnvironment},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setRequired(t)

			t.Setenv("OTEL_RESOURCE_ATTRIBUTES", test.raw)

			if test.dev {
				t.Setenv("LOCAL_DEV_ENVIRONMENT", "true")
			}

			cfg, err := Parse()
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}

			if got := cfg.DeploymentEnvironment(); got != test.want {
				t.Errorf("DeploymentEnvironment() = %q, want %q", got, test.want)
			}
		})
	}
}
