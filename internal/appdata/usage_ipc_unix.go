//go:build !windows

package appdata

import "path/filepath"

// UsageIPCEndpoint is the private Unix-domain socket for the usage agent.
func UsageIPCEndpoint() (string, error) {
	return filepath.Join(UsageDataRootPath(), "agent.sock"), nil
}

// UsageIPCSocketPath is kept as the Unix-only socket-path alias.
func UsageIPCSocketPath() string {
	endpoint, _ := UsageIPCEndpoint()
	return endpoint
}
