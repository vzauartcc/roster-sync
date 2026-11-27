package telemetry

import (
	"net/url"
	"os"
	"runtime"
	"runtime/debug"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
)

const (
	defaultDeploymentEnvironment     = "development"
	legacyDeploymentEnvironmentKey   = "deployment.environment"
	develBuildVersion                = "(devel)"
	unknownServiceInstanceIdentifier = "unknown"
)

func standardResourceAttributes(serviceName string) []attribute.KeyValue {
	environment := deploymentEnvironment()

	return []attribute.KeyValue{
		semconv.ServiceName(serviceName),
		semconv.ServiceVersion(serviceVersion()),
		semconv.ServiceInstanceID(serviceInstanceID()),
		semconv.DeploymentEnvironmentName(environment),
		// Legacy key kept alongside the semconv one: Grafana queries still use it.
		attribute.String(legacyDeploymentEnvironmentKey, environment),
	}
}

// deploymentEnvironment is the single reader of OTEL_RESOURCE_ATTRIBUTES for
// this service; no resource detector re-parses the same variable.
func deploymentEnvironment() string {
	for entry := range strings.SplitSeq(os.Getenv("OTEL_RESOURCE_ATTRIBUTES"), ",") {
		key, value, found := strings.Cut(entry, "=")
		if !found {
			continue
		}

		key = strings.TrimSpace(key)
		if key != legacyDeploymentEnvironmentKey && key != string(semconv.DeploymentEnvironmentNameKey) {
			continue
		}

		value = strings.TrimSpace(value)

		decoded, err := url.PathUnescape(value)
		if err == nil && decoded != "" {
			return decoded
		}

		if value != "" {
			return value
		}
	}

	return defaultDeploymentEnvironment
}

func serviceVersion() string {
	version := strings.TrimSpace(os.Getenv("APP_VERSION"))
	if version != "" {
		return version
	}

	info, ok := debug.ReadBuildInfo()
	if ok {
		version := buildInfoVersion(info)

		if version.revision != "" {
			if version.modified {
				version.revision += "-dirty"
			}

			return version.revision
		}

		if info.Main.Version != "" && info.Main.Version != develBuildVersion {
			return info.Main.Version
		}
	}

	return runtime.Version()
}

// buildVersion is the VCS revision baked into the binary at build time.
type buildVersion struct {
	revision string
	modified bool
}

func buildInfoVersion(info *debug.BuildInfo) buildVersion {
	var version buildVersion

	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			version.revision = setting.Value
		case "vcs.modified":
			version.modified = setting.Value == "true"
		}
	}

	return version
}

func serviceInstanceID() string {
	podName := strings.TrimSpace(os.Getenv("POD_NAME"))
	if podName != "" {
		return podName
	}

	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		return unknownServiceInstanceIdentifier
	}

	return hostname
}
