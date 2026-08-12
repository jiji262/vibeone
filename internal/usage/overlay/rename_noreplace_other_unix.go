//go:build !windows && !darwin && !linux

package overlay

import "fmt"

func renameNoReplace(int, string, int, string) error {
	return fmt.Errorf("atomic no-replace rename is not supported on this platform")
}
