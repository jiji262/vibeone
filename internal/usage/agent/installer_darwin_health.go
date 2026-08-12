//go:build darwin

package agent

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

type darwinPrintState struct {
	program   string
	arguments []string
	running   bool
}

func runCommand(ctx context.Context, command command) ([]byte, error) {
	return exec.CommandContext(ctx, command.name, command.args...).Output()
}

func (i *darwinInstaller) query(ctx context.Context, registration darwinRegistration) ([]byte, bool, error) {
	output, err := i.run(ctx, command{"/bin/launchctl", []string{"print", registration.target}})
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if err == nil {
		return output, true, nil
	}
	if code, ok := processExitCode(err); ok && code == launchctlPrintNotFound {
		return nil, false, nil
	}
	return nil, false, fmt.Errorf("query usage LaunchAgent: %w", err)
}

func darwinPrintMatches(output []byte, spec InstallSpec) bool {
	state := parseDarwinPrint(output)
	if !state.running || state.program != spec.Executable || len(state.arguments) != 2 {
		return false
	}
	return state.arguments[0] == spec.Executable && state.arguments[1] == UsageAgentRunArgument
}

func darwinRollbackSnapshot(output []byte, local registrationSnapshot, installed bool) registrationSnapshot {
	if !installed {
		return local
	}
	state := parseDarwinPrint(output)
	if len(state.arguments) != 2 || state.arguments[0] != state.program || state.arguments[1] != UsageAgentRunArgument {
		return local
	}
	spec, err := NewInstallSpec(state.program)
	if err != nil {
		return local
	}
	payload, err := MarshalDarwinLaunchAgent(spec)
	if err != nil {
		return local
	}
	return registrationSnapshot{data: payload, existed: true, ownerOnly: true}
}

func parseDarwinPrint(output []byte) darwinPrintState {
	state := darwinPrintState{}
	scanner := bufio.NewScanner(bytes.NewReader(output))
	inArguments := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if inArguments {
			if line == "}" {
				inArguments = false
			} else if line != "" {
				state.arguments = append(state.arguments, line)
			}
			continue
		}
		switch {
		case line == "arguments = {":
			inArguments = true
		case strings.HasPrefix(line, "program = "):
			state.program = strings.TrimPrefix(line, "program = ")
		case line == "state = running":
			state.running = true
		}
	}
	return state
}
