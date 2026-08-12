//go:build darwin

package agent

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestRegisteredExecutableReadsOnlyProgramArgumentsArray(t *testing.T) {
	payload := `<plist><dict>` +
		`<key>Other</key><array><string>/wrong</string></array>` +
		`<key>ProgramArguments</key><array><string>/right/cursorhub</string><string>--usage-agent</string></array>` +
		`</dict></plist>`
	executable, err := firstPlistProgramArgument(xml.NewDecoder(strings.NewReader(payload)))
	if err != nil {
		t.Fatal(err)
	}
	if executable != "/right/cursorhub" {
		t.Fatalf("registered executable = %q", executable)
	}
}
