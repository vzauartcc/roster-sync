package telemetry

import (
	"os"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
)

const (
	testServiceName = "zau-roster-sync"
	testVersion     = "v1.2.3"
	testEnvironment = "production"
)

func hostname(t *testing.T) string {
	t.Helper()

	name, err := os.Hostname()
	if err != nil {
		t.Fatalf("os.Hostname() error = %v", err)
	}

	return name
}

func TestStandardResourceAttributes(t *testing.T) {
	attributes := standardResourceAttributes(Options{
		ServiceName:           testServiceName,
		AppVersion:            testVersion,
		DeploymentEnvironment: testEnvironment,
		ResourceAttributes: map[string]string{
			"service.namespace": "zau",
			"custom.encoded":    "prod%2Fus",
		},
	})

	want := map[attribute.Key]string{
		semconv.ServiceNameKey:                        testServiceName,
		semconv.ServiceVersionKey:                     testVersion,
		semconv.ServiceInstanceIDKey:                  hostname(t),
		semconv.DeploymentEnvironmentNameKey:          testEnvironment,
		attribute.Key(legacyDeploymentEnvironmentKey): testEnvironment,
		attribute.Key("service.namespace"):            "zau",
		attribute.Key("custom.encoded"):               "prod/us",
	}

	if len(attributes) != len(want) {
		t.Fatalf("got %d attributes, want %d", len(attributes), len(want))
	}

	for _, attr := range attributes {
		expected, found := want[attr.Key]
		if !found {
			t.Fatalf("unexpected attribute %q", attr.Key)
		}

		got := attr.Value.AsString()
		if got != expected {
			t.Errorf("attribute %q = %q, want %q", attr.Key, got, expected)
		}
	}
}

func TestStandardResourceAttributesHonorOverrides(t *testing.T) {
	attributes := standardResourceAttributes(Options{
		ResourceAttributes: map[string]string{
			"service.name":        "env-service",
			"service.version":     "v9.9.9",
			"service.instance.id": "pod-1",
		},
	})

	want := map[attribute.Key]string{
		semconv.ServiceNameKey:       "env-service",
		semconv.ServiceVersionKey:    "v9.9.9",
		semconv.ServiceInstanceIDKey: "pod-1",
	}

	if len(attributes) != len(want) {
		t.Fatalf("got %d attributes, want %d: %v", len(attributes), len(want), attributes)
	}

	for _, attr := range attributes {
		expected, found := want[attr.Key]
		if !found {
			t.Fatalf("unexpected attribute %q", attr.Key)
		}

		if got := attr.Value.AsString(); got != expected {
			t.Errorf("attribute %q = %q, want %q", attr.Key, got, expected)
		}
	}
}

func TestServiceNameFallsBack(t *testing.T) {
	if got := serviceName(Options{}); got != DefaultServiceName {
		t.Errorf("serviceName() = %q, want %q", got, DefaultServiceName)
	}
}

func TestServiceVersionUsesAppVersion(t *testing.T) {
	got := serviceVersion(testVersion)
	if got != testVersion {
		t.Errorf("serviceVersion(%q) = %q, want %q", testVersion, got, testVersion)
	}
}

func TestServiceInstanceIDUsesHostname(t *testing.T) {
	got := serviceInstanceID()
	if got != hostname(t) {
		t.Errorf("serviceInstanceID() = %q, want %q", got, hostname(t))
	}
}
