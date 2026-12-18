package config

import (
	"context"
	"log/slog"
	"net/url"
	"os"
	"strings"

	"github.com/caarlos0/env/v11"
)

const (
	deploymentEnvironmentKey     = "deployment.environment"
	deploymentEnvironmentNameKey = "deployment.environment.name"

	developmentEnvironment = "development"
	productionEnvironment  = "production"

	nodeNameEnvKey = "K8S_NODE_NAME"
)

type Config struct {
	ZauAPIKey string `env:"ZAU_API_KEY,notEmpty"`
	ZauAPIURL string `env:"ZAU_API_URL,notEmpty"`

	VatusaAPIKey string `env:"VATUSA_API_KEY,notEmpty"`
	VatusaAPIURL string `env:"VATUSA_API_URL,notEmpty"`

	LocalDevEnv bool `env:"LOCAL_DEV_ENVIRONMENT" envDefault:"false"`

	AppVersion string `env:"APP_VERSION"`

	Telemetry Telemetry
}

// Telemetry holds the OTel vars read here; the SDK reads the exporter vars itself.
type Telemetry struct {
	SDKDisabled        bool   `env:"OTEL_SDK_DISABLED"        envDefault:"false"`
	ServiceName        string `env:"OTEL_SERVICE_NAME"        envDefault:""`
	ResourceAttributes EnvMap `env:"OTEL_RESOURCE_ATTRIBUTES" envDefault:""`
}

type EnvMap map[string]string

func (e *EnvMap) UnmarshalText(text []byte) error {
	raw := strings.TrimSpace(string(text))
	if raw == "" {
		*e = make(map[string]string)

		return nil
	}

	result := make(map[string]string)

	for pair := range strings.SplitSeq(raw, ",") {
		parts := strings.SplitN(strings.TrimSpace(pair), "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		if key == "" || value == "" {
			continue
		}

		result[key] = value
	}

	*e = result

	return nil
}

// Load parses the environment and exits when it is invalid.
func Load(ctx context.Context) *Config {
	cfg, err := Parse()
	if err != nil {
		slog.ErrorContext(ctx, "failed to parse environment variables", "error", err)
		os.Exit(1)
	}

	return cfg
}

func Parse() (*Config, error) {
	cfg := &Config{}

	err := env.Parse(cfg)
	if err != nil {
		return nil, err
	}

	cfg.Telemetry.stampNodeName()

	return cfg, nil
}

func (t *Telemetry) stampNodeName() {
	if _, exists := t.ResourceAttributes["k8s.node.name"]; exists {
		return
	}

	node := strings.TrimSpace(os.Getenv(nodeNameEnvKey))
	if node == "" {
		return
	}

	if t.ResourceAttributes == nil {
		t.ResourceAttributes = EnvMap{}
	}

	t.ResourceAttributes["k8s.node.name"] = node
}

func (c *Config) IsDev() bool {
	return c.LocalDevEnv
}

func (c *Config) DeploymentEnvironment() string {
	environment := ""

	for _, key := range []string{deploymentEnvironmentKey, deploymentEnvironmentNameKey} {
		value := strings.TrimSpace(c.Telemetry.ResourceAttributes[key])
		if value == "" {
			continue
		}

		environment = value

		decoded, err := url.PathUnescape(value)
		if err == nil && decoded != "" {
			environment = decoded
		}

		break
	}

	if c.IsDev() {
		return developmentEnvironment
	}

	if environment != "" {
		return environment
	}

	return productionEnvironment
}
