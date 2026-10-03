//go:build !darwin && !linux && !windows

package logger

import (
	"errors"
	"os"
)

func redirectStderrTo(*os.File) error {
	return errors.New("crash output redirection is unsupported on this platform")
}
