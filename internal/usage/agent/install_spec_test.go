package agent

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestInstallRegistrationNamesAreStable(t *testing.T) {
	if MacLaunchAgentLabel != "com.cursorhub.usage-agent" {
		t.Fatalf("mac label = %q", MacLaunchAgentLabel)
	}
	if MacLaunchAgentFilename != "com.cursorhub.usage-agent.plist" {
		t.Fatalf("mac filename = %q", MacLaunchAgentFilename)
	}
	if WindowsTaskName != `\CursorHub\UsageAgent` {
		t.Fatalf("windows task = %q", WindowsTaskName)
	}
}

func TestInstallSpecUsesOnlyCurrentExecutableAndUsageFlag(t *testing.T) {
	spec, err := NewInstallSpec("/Applications/Cursor & Hub.app/Contents/MacOS/cursorhub")
	if err != nil {
		t.Fatal(err)
	}
	if len(spec.Arguments) != 1 || spec.Arguments[0] != "--usage-agent" {
		t.Fatalf("arguments = %#v", spec.Arguments)
	}
	if _, err := NewInstallSpec("relative/cursorhub"); err == nil {
		t.Fatal("relative executable accepted")
	}
}

func TestDarwinPlistEscapesExecutableAndRunsAtLoad(t *testing.T) {
	spec, _ := NewInstallSpec("/Applications/Cursor & Hub.app/Contents/MacOS/cursorhub")
	payload, err := MarshalDarwinLaunchAgent(spec)
	if err != nil {
		t.Fatal(err)
	}
	text := string(payload)
	for _, want := range []string{
		"<string>com.cursorhub.usage-agent</string>",
		"<string>/Applications/Cursor &amp; Hub.app/Contents/MacOS/cursorhub</string>",
		"<string>--usage-agent</string>",
		"<key>RunAtLoad</key><true/>",
		"<key>KeepAlive</key><dict><key>SuccessfulExit</key><false/></dict>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("plist missing %q\n%s", want, text)
		}
	}
}

func TestWindowsTaskXMLUsesCurrentUserLeastPrivilegeAndNoTimeLimit(t *testing.T) {
	spec, _ := NewInstallSpec(`C:\Program Files\Cursor & Hub\cursorhub.exe`)
	payload, err := MarshalWindowsTask(spec, `S-1-5-21-1234`)
	if err != nil {
		t.Fatal(err)
	}
	if err := xml.Unmarshal(payload, new(any)); err != nil {
		t.Fatalf("invalid XML: %v", err)
	}
	text := string(payload)
	for _, want := range []string{
		"<SecurityDescriptor>D:P(A;;GA;;;SY)(A;;GA;;;S-1-5-21-1234)</SecurityDescriptor>",
		"<UserId>S-1-5-21-1234</UserId>", "<LogonType>InteractiveToken</LogonType>",
		"<RunLevel>LeastPrivilege</RunLevel>", "<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>",
		"<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>", "<RestartOnFailure>", "<Hidden>true</Hidden>",
		`<Command>C:\Program Files\Cursor &amp; Hub\cursorhub.exe</Command>`,
		"<Arguments>--usage-agent</Arguments>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("task XML missing %q\n%s", want, text)
		}
	}
}
