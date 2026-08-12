package runtime

import "errors"

func (registry *OutboxRegistry) recordFailure(code string) {
	registry.health.setFailure(code)
}

func (registry *OutboxRegistry) recordPlannerFailure(err error) {
	code := OutboxPlannerUnavailableCode
	if errors.Is(err, ErrOutboxSnapshotUnavailable) {
		code = OutboxSnapshotUnavailableCode
	} else if errors.Is(err, ErrOutboxRegistryClosed) {
		code = OutboxRegistryClosedCode
	}
	registry.recordFailure(code)
}

func (registry *OutboxRegistry) clearFailures() {
	for _, code := range []string{OutboxPlannerUnavailableCode, OutboxSnapshotUnavailableCode,
		OutboxRegistryClosedCode, OutboxRetryableCode, OutboxDiagnosticPersistCode} {
		registry.health.clearFailure(code)
	}
}
