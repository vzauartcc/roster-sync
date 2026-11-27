package telemetry

import (
	"context"
	"testing"
)

func TestInitNoOpsWhenSDKDisabled(t *testing.T) {
	t.Setenv("OTEL_SDK_DISABLED", "true")

	shutdown, err := Init(context.Background(), testServiceName)
	if err != nil {
		t.Fatalf("Init() error = %v, want nil", err)
	}

	if shutdown == nil {
		t.Fatal("Init() returned a nil shutdown func")
	}

	err = shutdown(context.Background())
	if err != nil {
		t.Errorf("shutdown() error = %v, want nil", err)
	}
}

func TestInitNoOpsWhenSDKDisabledIsCaseInsensitive(t *testing.T) {
	t.Setenv("OTEL_SDK_DISABLED", "TRUE")

	shutdown, err := Init(context.Background(), testServiceName)
	if err != nil {
		t.Fatalf("Init() error = %v, want nil", err)
	}

	err = shutdown(context.Background())
	if err != nil {
		t.Errorf("shutdown() error = %v, want nil", err)
	}
}
