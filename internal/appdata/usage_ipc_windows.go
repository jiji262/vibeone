//go:build windows

package appdata

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

const usageIPCPipePrefix = `\\.\pipe\vibeone-usage-`

// UsageIPCEndpoint returns the current-user named pipe for the usage agent.
func UsageIPCEndpoint() (string, error) {
	sid, err := currentUserSID()
	if err != nil {
		return "", fmt.Errorf("get current user SID: %w", err)
	}
	sum := sha256.Sum256([]byte(sid))
	return usageIPCPipePrefix + hex.EncodeToString(sum[:8]), nil
}
