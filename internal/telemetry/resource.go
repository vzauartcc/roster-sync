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
		attribute.String(legacyDeploymentEnvironmentKey, environment),
	}
}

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
		revision, modified := buildInfoVersion(info)

		if revision != "" {
			if modified {
				revision += "-dirty"
			}

			return revision
		}

		if info.Main.Version != "" && info.Main.Version != develBuildVersion {
			return info.Main.Version
		}
	}

	return runtime.Version()
}

func buildInfoVersion(info *debug.BuildInfo) (string, bool) {
	revision := ""
	modified := false

	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}

	return revision, modified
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
