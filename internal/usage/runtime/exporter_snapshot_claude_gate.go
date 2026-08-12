package runtime

import "errors"

func claudeTelemetryEnabled(env map[string]string) (bool, bool, error) {
	enabled, err := claudeBooleanGate(env["CLAUDE_CODE_ENABLE_TELEMETRY"])
	if err != nil || !enabled {
		return enabled, false, err
	}
	primary, err := claudeBooleanGate(env["CLAUDE_CODE_ENHANCED_TELEMETRY_BETA"])
	if err != nil {
		return false, false, err
	}
	alias, err := claudeBooleanGate(env["ENABLE_ENHANCED_TELEMETRY_BETA"])
	if err != nil {
		return false, false, err
	}
	return true, primary || alias, nil
}

func claudeBooleanGate(value string) (bool, error) {
	switch value {
	case "", "0":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, errors.New("Claude original telemetry gate is invalid")
	}
}
