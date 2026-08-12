package agent

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"cursor/internal/appdata"
)

const ipcTokenBytes = 32
const ipcTokenEncodedBytes = 43

// IPCPaths identifies all local ownership endpoints used by the usage agent.
type IPCPaths struct {
	Endpoint string
	Token    string
	Leader   string
}

func DefaultIPCPaths() (IPCPaths, error) {
	endpoint, err := appdata.UsageIPCEndpoint()
	if err != nil {
		return IPCPaths{}, err
	}
	return IPCPaths{
		Endpoint: endpoint,
		Token:    appdata.UsageIPCTokenPath(),
		Leader:   appdata.UsageAgentLockPath(),
	}, nil
}

func (p IPCPaths) validateEndpoint() error {
	if strings.TrimSpace(p.Endpoint) == "" {
		return fmt.Errorf("usage IPC endpoint is empty")
	}
	return nil
}

func (p IPCPaths) validateToken() error {
	if strings.TrimSpace(p.Token) == "" {
		return fmt.Errorf("usage IPC token path is empty")
	}
	return nil
}

func LoadOrCreateIPCToken(paths IPCPaths) (string, error) {
	if err := paths.validateToken(); err != nil {
		return "", err
	}
	value, err := readIPCToken(paths.Token)
	if err == nil {
		return validateIPCToken(value)
	}
	if !isNotExist(err) {
		return "", err
	}
	buffer := make([]byte, ipcTokenBytes)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate usage IPC token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(buffer)
	if err := createIPCToken(paths.Token, token); err != nil {
		if !isAlreadyExists(err) {
			return "", err
		}
		value, err = readIPCToken(paths.Token)
		if err != nil {
			return "", err
		}
		return validateIPCToken(value)
	}
	return token, nil
}

func ReadIPCToken(paths IPCPaths) (string, error) {
	if err := paths.validateToken(); err != nil {
		return "", err
	}
	value, err := readIPCToken(paths.Token)
	if err != nil {
		return "", err
	}
	return validateIPCToken(value)
}

func validateIPCToken(value string) (string, error) {
	if len(value) != ipcTokenEncodedBytes {
		return "", fmt.Errorf("usage IPC token is invalid")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(decoded) != ipcTokenBytes {
		return "", fmt.Errorf("usage IPC token is invalid")
	}
	return value, nil
}

func readExactIPCToken(reader io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(reader, ipcTokenEncodedBytes+1))
	if err != nil {
		return "", fmt.Errorf("read usage IPC token: %w", err)
	}
	if len(data) != ipcTokenEncodedBytes {
		return "", fmt.Errorf("usage IPC token has invalid length")
	}
	return string(data), nil
}

// VerifyIPCToken compares transport credentials without content-dependent timing.
func VerifyIPCToken(expected, provided string) bool {
	if len(expected) != ipcTokenEncodedBytes || len(provided) != ipcTokenEncodedBytes {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) == 1
}

func usageRelativePath(path string) (string, bool) {
	relative, err := filepath.Rel(appdata.UsageDataRootPath(), path)
	if err != nil || filepath.IsAbs(relative) || relative == "." || relative == ".." {
		return "", false
	}
	if strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", false
	}
	return relative, true
}
