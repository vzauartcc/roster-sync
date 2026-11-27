package telemetry

import (
	"testing"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
)

const (
	testServiceName = "zau-roster-sync"
	testVersion     = "v1.2.3"
	testPodName     = "pod-1"
	testEnvironment = "production"
)

func TestStandardResourceAttributes(t *testing.T) {
	t.Setenv("APP_VERSION", testVersion)
	t.Setenv("POD_NAME", testPodName)
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", legacyDeploymentEnvironmentKey+"="+testEnvironment)

	attributes := standardResourceAttributes(testServiceName)
	want := map[attribute.Key]string{
		semconv.ServiceNameKey:                        testServiceName,
		semconv.ServiceVersionKey:                     testVersion,
		semconv.ServiceInstanceIDKey:                  testPodName,
		semconv.DeploymentEnvironmentNameKey:          testEnvironment,
		attribute.Key(legacyDeploymentEnvironmentKey): testEnvironment,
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

func TestDeploymentEnvironment(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"legacy key", legacyDeploymentEnvironmentKey + "=production", "production"},
		{"standard key", string(semconv.DeploymentEnvironmentNameKey) + "=staging,other=value", "staging"},
		{"url encoded", legacyDeploymentEnvironmentKey + "=prod%2Fus", "prod/us"},
		{"default", "service.name=other", defaultDeploymentEnvironment},
		{"empty", "", defaultDeploymentEnvironment},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("OTEL_RESOURCE_ATTRIBUTES", test.raw)

			got := deploymentEnvironment()
			if got != test.want {
				t.Errorf("deploymentEnvironment() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestServiceVersionUsesAppVersion(t *testing.T) {
	t.Setenv("APP_VERSION", testVersion)

	got := serviceVersion()
	if got != testVersion {
		t.Errorf("serviceVersion() = %q, want %q", got, testVersion)
	}
}

func TestServiceInstanceIDUsesPodName(t *testing.T) {
	t.Setenv("POD_NAME", testPodName)

	got := serviceInstanceID()
	if got != testPodName {
		t.Errorf("serviceInstanceID() = %q, want %q", got, testPodName)
	}
}
