package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"cursor/internal/appdata"
)

// executableReceipt records which build the registered agent was last started
// from. Replacing CursorHub.app in place leaves the running agent serving the
// previous binary — launchd keeps the old process and applyInstall takes the
// "already installed" fast path — so a manual update silently keeps stale RPC
// behaviour until the user logs out.
type executableReceipt struct {
	Path       string `json:"path"`
	SizeBytes  int64  `json:"sizeBytes"`
	ModifiedAt int64  `json:"modifiedAtUnixNano"`
}

const executableReceiptRelative = "agent-executable.json"

func currentExecutableReceipt(path string) (executableReceipt, error) {
	info, err := os.Stat(path)
	if err != nil {
		return executableReceipt{}, fmt.Errorf("stat usage agent executable: %w", err)
	}
	return executableReceipt{Path: path, SizeBytes: info.Size(), ModifiedAt: info.ModTime().UnixNano()}, nil
}

func loadExecutableReceipt() (executableReceipt, bool) {
	file, err := appdata.SecureOpenFile(executableReceiptRelative, os.O_RDONLY, appdata.UsageFileMode())
	if err != nil {
		return executableReceipt{}, false
	}
	defer file.Close()
	var stored executableReceipt
	if json.NewDecoder(file).Decode(&stored) != nil || strings.TrimSpace(stored.Path) == "" {
		return executableReceipt{}, false
	}
	return stored, true
}

func storeExecutableReceipt(receipt executableReceipt) error {
	payload, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	file, temporary, err := appdata.SecureCreateTemp(".", "agent-executable")
	if err != nil {
		return err
	}
	defer func() {
		_ = file.Close()
		_ = appdata.SecureRemove(temporary)
	}()
	if err := file.Chmod(0o600); err != nil {
		return err
	}
	if _, err := file.Write(append(payload, '\n')); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return appdata.FinalizeUsageAtomic(temporary, executableReceiptRelative)
}

// executableChanged reports whether the installed binary differs from the one
// the running agent was started from.
func executableChanged(current executableReceipt) bool {
	stored, found := loadExecutableReceipt()
	if !found {
		return true
	}
	return stored != current
}
