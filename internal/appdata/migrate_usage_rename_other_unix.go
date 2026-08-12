//go:build !windows && !darwin && !linux

package appdata

// Platforms without an atomic no-replace rename preserve legacy data in place.
func renameAssistantDirectoryNoReplace(homeFD int, source, target string) error {
	return errAssistantNoReplaceUnsupported
}
