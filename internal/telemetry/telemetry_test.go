package telemetry

import (
	"context"
	"testing"
)

func TestInitNoOpsWhenSDKDisabled(t *testing.T) {
	shutdown, err := Init(context.Background(), Options{
		ServiceName: testServiceName,
		SDKDisabled: true,
	})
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
