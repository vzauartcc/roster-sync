package telemetry

import (
	"os"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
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
		ServiceName:        testServiceName,
		AppVersion:         testVersion,
		ResourceAttributes: legacyDeploymentEnvironmentKey + "=" + testEnvironment,
	})

	want := map[attribute.Key]string{
		semconv.ServiceNameKey:                        testServiceName,
		semconv.ServiceVersionKey:                     testVersion,
		semconv.ServiceInstanceIDKey:                  hostname(t),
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
			got := deploymentEnvironment(test.raw)
			if got != test.want {
				t.Errorf("deploymentEnvironment(%q) = %q, want %q", test.raw, got, test.want)
			}
		})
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
