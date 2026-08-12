//go:build windows

package appdata

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// UsageIPCEndpoint returns the current-user named pipe for the usage agent.
func UsageIPCEndpoint() (string, error) {
	sid, err := currentUserSID()
	if err != nil {
		return "", fmt.Errorf("get current user SID: %w", err)
	}
	sum := sha256.Sum256([]byte(sid))
	return `\\.\pipe\cursorhub-usage-` + hex.EncodeToString(sum[:8]), nil
}
