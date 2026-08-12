//go:build windows

package agent

import (
	"context"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"os/exec"
	"strings"
	"unicode/utf16"
)

type windowsTaskXML struct {
	Registration windowsRegistrationXML `xml:"RegistrationInfo"`
	Triggers     windowsTriggersXML     `xml:"Triggers"`
	Principals   windowsPrincipalsXML   `xml:"Principals"`
	Settings     windowsSettingsXML     `xml:"Settings"`
	Actions      windowsActionsXML      `xml:"Actions"`
}

type windowsRegistrationXML struct {
	SecurityDescriptor string `xml:"SecurityDescriptor"`
}

type windowsTriggersXML struct {
	Logons []windowsLogonTriggerXML `xml:"LogonTrigger"`
	Other  []windowsUnknownXML      `xml:",any"`
}

type windowsLogonTriggerXML struct {
	Enabled string              `xml:"Enabled"`
	UserID  string              `xml:"UserId"`
	Other   []windowsUnknownXML `xml:",any"`
}

type windowsPrincipalsXML struct {
	Principals []windowsPrincipalXML `xml:"Principal"`
}

type windowsPrincipalXML struct {
	ID        string              `xml:"id,attr"`
	UserID    string              `xml:"UserId"`
	LogonType string              `xml:"LogonType"`
	RunLevel  string              `xml:"RunLevel"`
	Other     []windowsUnknownXML `xml:",any"`
}

type windowsSettingsXML struct {
	MultipleInstances string                   `xml:"MultipleInstancesPolicy"`
	DisallowBattery   string                   `xml:"DisallowStartIfOnBatteries"`
	StopOnBattery     string                   `xml:"StopIfGoingOnBatteries"`
	StartWhenReady    string                   `xml:"StartWhenAvailable"`
	AllowDemand       string                   `xml:"AllowStartOnDemand"`
	Enabled           string                   `xml:"Enabled"`
	Hidden            string                   `xml:"Hidden"`
	RequireNetwork    string                   `xml:"RunOnlyIfNetworkAvailable"`
	ExecutionLimit    string                   `xml:"ExecutionTimeLimit"`
	Restart           windowsRestartFailureXML `xml:"RestartOnFailure"`
}

type windowsRestartFailureXML struct {
	Interval string `xml:"Interval"`
	Count    string `xml:"Count"`
}

type windowsActionsXML struct {
	Context string              `xml:"Context,attr"`
	Execs   []windowsExecXML    `xml:"Exec"`
	Other   []windowsUnknownXML `xml:",any"`
}

type windowsUnknownXML struct{ XMLName xml.Name }

type windowsExecXML struct {
	Command   string              `xml:"Command"`
	Arguments string              `xml:"Arguments"`
	Other     []windowsUnknownXML `xml:",any"`
}

func queryTaskCommand(ctx context.Context, args []string) ([]byte, error) {
	path, err := taskCommandPath()
	if err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, path, args...).Output()
}

func (i *windowsInstaller) queryForInstall(ctx context.Context) ([]byte, bool, error) {
	if i.query == nil {
		return nil, false, fmt.Errorf("usage agent task definition query is not configured")
	}
	args := []string{"/Query", "/TN", WindowsTaskName, "/XML", "/HRESULT"}
	output, err := i.query(ctx, args)
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if err == nil {
		return output, true, nil
	}
	if isWindowsTaskExit(err, windowsTaskNotFound) {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("query usage agent task definition: %w", err)
}

func windowsTaskMatches(output []byte, spec InstallSpec, userID string) bool {
	var task windowsTaskXML
	if err := xml.Unmarshal(decodeWindowsTaskXML(output), &task); err != nil {
		return false
	}
	return windowsTaskIdentityMatches(task, userID) &&
		windowsTaskSettingsMatch(task.Settings) && windowsTaskActionsMatch(task.Actions, spec)
}

func windowsRollbackSnapshot(output []byte, local windowsRegistrationSnapshot, installed bool) (windowsRegistrationSnapshot, error) {
	if !installed {
		return local, nil
	}
	if len(output) == 0 || len(output) > maxRegistrationBytes {
		return windowsRegistrationSnapshot{}, fmt.Errorf("query usage agent task definition: invalid size")
	}
	var root struct{ XMLName xml.Name }
	if err := xml.Unmarshal(decodeWindowsTaskXML(output), &root); err != nil || root.XMLName.Local != "Task" {
		return windowsRegistrationSnapshot{}, fmt.Errorf("query usage agent task definition: invalid XML")
	}
	return windowsRegistrationSnapshot{data: append([]byte(nil), output...), existed: true}, nil
}

func windowsTaskIdentityMatches(task windowsTaskXML, userID string) bool {
	if len(task.Triggers.Logons) != 1 || len(task.Triggers.Other) != 0 || len(task.Principals.Principals) != 1 {
		return false
	}
	trigger, principal := task.Triggers.Logons[0], task.Principals.Principals[0]
	return windowsTaskSecurityMatches(task.Registration, userID) && windowsTriggerMatches(trigger, userID) &&
		windowsPrincipalMatches(principal, userID)
}

func windowsTaskSecurityMatches(registration windowsRegistrationXML, userID string) bool {
	return strings.TrimSpace(registration.SecurityDescriptor) == windowsTaskSDDL(userID)
}

func windowsTriggerMatches(trigger windowsLogonTriggerXML, userID string) bool {
	return len(trigger.Other) == 0 && strings.TrimSpace(trigger.Enabled) == "true" &&
		strings.TrimSpace(trigger.UserID) == userID
}

func windowsPrincipalMatches(principal windowsPrincipalXML, userID string) bool {
	return len(principal.Other) == 0 && strings.TrimSpace(principal.ID) == "Author" &&
		strings.TrimSpace(principal.UserID) == userID && strings.TrimSpace(principal.LogonType) == "InteractiveToken" &&
		strings.TrimSpace(principal.RunLevel) == "LeastPrivilege"
}

func windowsTaskSettingsMatch(settings windowsSettingsXML) bool {
	return windowsTaskPolicyMatches(settings) && windowsTaskAvailabilityMatches(settings) &&
		windowsTaskRestartMatches(settings)
}

func windowsTaskPolicyMatches(settings windowsSettingsXML) bool {
	return strings.TrimSpace(settings.MultipleInstances) == "IgnoreNew" &&
		strings.TrimSpace(settings.DisallowBattery) == "false" && strings.TrimSpace(settings.StopOnBattery) == "false"
}

func windowsTaskAvailabilityMatches(settings windowsSettingsXML) bool {
	return strings.TrimSpace(settings.StartWhenReady) == "true" && strings.TrimSpace(settings.AllowDemand) == "true" &&
		strings.TrimSpace(settings.Enabled) == "true" && strings.TrimSpace(settings.Hidden) == "true" &&
		strings.TrimSpace(settings.RequireNetwork) == "false"
}

func windowsTaskRestartMatches(settings windowsSettingsXML) bool {
	return strings.TrimSpace(settings.ExecutionLimit) == "PT0S" &&
		strings.TrimSpace(settings.Restart.Interval) == "PT1M" && strings.TrimSpace(settings.Restart.Count) == "3"
}

func windowsTaskActionsMatch(actions windowsActionsXML, spec InstallSpec) bool {
	if len(actions.Execs) != 1 || len(actions.Other) != 0 {
		return false
	}
	exec := actions.Execs[0]
	return len(exec.Other) == 0 && strings.TrimSpace(actions.Context) == "Author" &&
		strings.TrimSpace(exec.Command) == spec.Executable &&
		strings.TrimSpace(exec.Arguments) == UsageAgentRunArgument
}

func decodeWindowsTaskXML(data []byte) []byte {
	if len(data) < 2 || data[0] != 0xff && data[0] != 0xfe {
		return data
	}
	littleEndian := data[0] == 0xff
	words := make([]uint16, 0, (len(data)-2)/2)
	for offset := 2; offset+1 < len(data); offset += 2 {
		if littleEndian {
			words = append(words, binary.LittleEndian.Uint16(data[offset:]))
		} else {
			words = append(words, binary.BigEndian.Uint16(data[offset:]))
		}
	}
	decoded := string(utf16.Decode(words))
	if strings.HasPrefix(decoded, "<?xml") {
		if end := strings.Index(decoded, "?>"); end >= 0 {
			decoded = decoded[end+2:]
		}
	}
	return []byte(decoded)
}
