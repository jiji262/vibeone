//go:build windows

package agent

import (
	"encoding/xml"
	"fmt"
	"io"

	"cursor/internal/appdata"
)

type taskRegistration struct {
	Actions struct {
		Exec struct {
			Command string `xml:"Command"`
		} `xml:"Exec"`
	} `xml:"Actions"`
}

func registeredUsageExecutable() (string, error) {
	file, err := appdata.SecureOpenFile("usage-agent-task.xml", 0, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	var registration taskRegistration
	decoder := xml.NewDecoder(io.LimitReader(file, maxRegistrationBytes+1))
	if err := decoder.Decode(&registration); err != nil {
		return "", err
	}
	if registration.Actions.Exec.Command == "" {
		return "", fmt.Errorf("usage task has no executable")
	}
	return registration.Actions.Exec.Command, nil
}
