package runtime

// RecordOTelStartupFailure projects only the stable diagnostic code.
func (health *RuntimeHealth) RecordOTelStartupFailure(_ string) {
	if health != nil {
		health.setFailure(OTelStartupFailureCode)
	}
}

// ClearOTelStartupFailure clears the degraded-start diagnostic after recovery.
func (health *RuntimeHealth) ClearOTelStartupFailure() {
	if health != nil {
		health.clearFailure(OTelStartupFailureCode)
	}
}
