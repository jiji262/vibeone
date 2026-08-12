package appdata

import "path/filepath"

// UsageOTelTokenPath returns the private authentication token for the local OTLP receiver.
func UsageOTelTokenPath() string {
	return filepath.Join(UsageDataRootPath(), "otel.token")
}
