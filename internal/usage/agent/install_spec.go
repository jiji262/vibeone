package agent

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"path/filepath"
	"strings"
)

const (
	MacLaunchAgentLabel    = "com.cursorhub.usage-agent"
	MacLaunchAgentFilename = MacLaunchAgentLabel + ".plist"
	WindowsTaskName        = `\CursorHub\UsageAgent`
	UsageAgentRunArgument  = "--usage-agent"
	maxRegistrationBytes   = 1 << 20
)

// InstallSpec describes the command registered with the operating system.
type InstallSpec struct {
	Executable string
	Arguments  []string
}

func NewInstallSpec(executable string) (InstallSpec, error) {
	if !isAbsoluteExecutable(executable) {
		return InstallSpec{}, fmt.Errorf("usage agent executable must be absolute")
	}
	if strings.ContainsRune(executable, 0) {
		return InstallSpec{}, fmt.Errorf("usage agent executable contains NUL")
	}
	return InstallSpec{Executable: executable, Arguments: []string{UsageAgentRunArgument}}, nil
}

func isAbsoluteExecutable(path string) bool {
	if filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) {
		return true
	}
	return len(path) >= 3 && path[1] == ':' && (path[2] == '\\' || path[2] == '/')
}

func (s InstallSpec) validate() error {
	if !isAbsoluteExecutable(s.Executable) {
		return fmt.Errorf("usage agent executable must be absolute")
	}
	if len(s.Arguments) != 1 || s.Arguments[0] != UsageAgentRunArgument {
		return fmt.Errorf("usage agent arguments must be %q", UsageAgentRunArgument)
	}
	return nil
}

// MarshalDarwinLaunchAgent returns the fixed per-user LaunchAgent definition.
func MarshalDarwinLaunchAgent(spec InstallSpec) ([]byte, error) {
	if err := spec.validate(); err != nil {
		return nil, err
	}
	var executable bytes.Buffer
	if err := xml.EscapeText(&executable, []byte(spec.Executable)); err != nil {
		return nil, err
	}
	payload := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "https://www.apple.com/DTDs/PropertyList-1.0.dtd">` +
		`<plist version="1.0"><dict>` +
		`<key>Label</key><string>` + MacLaunchAgentLabel + `</string>` +
		`<key>ProgramArguments</key><array><string>` + executable.String() + `</string>` +
		`<string>` + UsageAgentRunArgument + `</string></array>` +
		`<key>RunAtLoad</key><true/><key>KeepAlive</key><dict>` +
		`<key>SuccessfulExit</key><false/></dict>` +
		`</dict></plist>`
	return []byte(payload), nil
}

// MarshalWindowsTask returns a Task Scheduler XML definition for one user.
func MarshalWindowsTask(spec InstallSpec, userID string) ([]byte, error) {
	if err := spec.validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(userID) == "" || strings.ContainsRune(userID, 0) {
		return nil, fmt.Errorf("windows task user is empty")
	}
	command, err := escapeXML(spec.Executable)
	if err != nil {
		return nil, err
	}
	user, err := escapeXML(userID)
	if err != nil {
		return nil, err
	}
	security, err := escapeXML(windowsTaskSDDL(userID))
	if err != nil {
		return nil, err
	}
	payload := windowsTaskPrefix + security + windowsTaskTrigger + user
	payload += windowsTaskPrincipal + user + windowsTaskMiddle + command + windowsTaskSuffix
	return []byte(payload), nil
}

func escapeXML(value string) (string, error) {
	var result bytes.Buffer
	if err := xml.EscapeText(&result, []byte(value)); err != nil {
		return "", err
	}
	return result.String(), nil
}

func windowsTaskSDDL(userID string) string {
	return "D:P(A;;GA;;;SY)(A;;GA;;;" + userID + ")"
}

const windowsTaskPrefix = `<?xml version="1.0" encoding="UTF-8"?><Task version="1.4" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task"><RegistrationInfo><SecurityDescriptor>`
const windowsTaskTrigger = `</SecurityDescriptor></RegistrationInfo><Triggers><LogonTrigger><Enabled>true</Enabled><UserId>`
const windowsTaskPrincipal = `</UserId></LogonTrigger></Triggers><Principals><Principal id="Author"><UserId>`
const windowsTaskMiddle = `</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals><Settings><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><StartWhenAvailable>true</StartWhenAvailable><AllowStartOnDemand>true</AllowStartOnDemand><Enabled>true</Enabled><Hidden>true</Hidden><RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable><ExecutionTimeLimit>PT0S</ExecutionTimeLimit><RestartOnFailure><Interval>PT1M</Interval><Count>3</Count></RestartOnFailure></Settings><Actions Context="Author"><Exec><Command>`
const windowsTaskSuffix = `</Command><Arguments>--usage-agent</Arguments></Exec></Actions></Task>`
