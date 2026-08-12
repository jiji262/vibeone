package appdata

import "path/filepath"

// UsageAgentIntentPath stores the user's durable desired registration state.
func UsageAgentIntentPath() string {
	return filepath.Join(UsageDataRootPath(), "agent-intent.json")
}

// UsageAgentControlLockPath serializes intent and registration transactions.
func UsageAgentControlLockPath() string {
	return filepath.Join(UsageDataRootPath(), "agent-control.lock")
}
