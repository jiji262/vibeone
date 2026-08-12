//go:build darwin

package agent

import (
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func registeredUsageExecutable() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(home, "Library", "LaunchAgents", MacLaunchAgentFilename)
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return firstPlistProgramArgument(xml.NewDecoder(io.LimitReader(file, maxRegistrationBytes+1)))
}

func firstPlistProgramArgument(decoder *xml.Decoder) (string, error) {
	inArguments := false
	wantArguments := false
	for {
		token, err := decoder.Token()
		if err != nil {
			if err == io.EOF {
				return "", fmt.Errorf("usage LaunchAgent has no executable")
			}
			return "", err
		}
		switch value := token.(type) {
		case xml.StartElement:
			if value.Name.Local == "key" {
				var key string
				if err := decoder.DecodeElement(&key, &value); err != nil {
					return "", err
				}
				wantArguments = key == "ProgramArguments"
			} else if value.Name.Local == "array" {
				inArguments = wantArguments
				wantArguments = false
			} else if inArguments && value.Name.Local == "string" {
				var executable string
				if err := decoder.DecodeElement(&executable, &value); err != nil {
					return "", err
				}
				return executable, nil
			}
		case xml.EndElement:
			if value.Name.Local == "array" {
				inArguments = false
			}
		}
	}
}
