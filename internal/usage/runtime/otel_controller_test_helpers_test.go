package runtime

import (
	"testing"
	"time"
)

type degradedControllerCallbacks struct {
	failure  func(string, error)
	recovery func()
}

func newDegradedOTelControllerWithCallbacks(t *testing.T, factory OTelRuntimeFactory,
	callbacks degradedControllerCallbacks) *OTelController {
	t.Helper()
	controller, err := NewOTelController(OTelControllerConfig{
		Settings: &controllerSettings{enabled: true}, Factory: factory,
		RollbackTimeout: 100 * time.Millisecond, AllowDegradedStart: true,
		OnStartupFailure: callbacks.failure, OnStartupRecovery: callbacks.recovery,
	})
	if err != nil {
		t.Fatal(err)
	}
	return controller
}
