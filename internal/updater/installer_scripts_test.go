package updater

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShellUpdateFailuresBeforeBackupRestoreIntentAndRestart(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		for _, failure := range []string{"temp", "extract", "payload"} {
			for _, enabled := range []bool{false, true} {
				name := fmt.Sprintf("%s/%s/enabled=%v", platform, failure, enabled)
				t.Run(name, func(t *testing.T) {
					result := runShellRecoveryFixture(t, platform, failure, enabled)
					wantInstalls := 0
					if enabled {
						wantInstalls = 1
					}
					if installs := strings.Count(result, "install"); installs != wantInstalls {
						t.Fatalf("recovery log = %q, installs=%d want=%d", result, installs, wantInstalls)
					}
					if strings.Count(result, "start") != 1 {
						t.Fatalf("recovery log = %q, want one restart", result)
					}
				})
			}
		}
	}
}

func TestWindowsPreBackupFailureRestoresOldIntentAndOriginalError(t *testing.T) {
	want := []string{
		"function Restore-UsageUpdateFailure",
		"if ($BackupReady -and (Test-Path -LiteralPath $BackupExecutable))",
		"if ($UsageAgentEnabled -ne 1) { return }",
		"Start-Process -FilePath $TargetExecutable",
		"$OriginalError = $_",
		"Restore-UsageUpdateFailure",
		"throw $OriginalError",
	}
	for _, fragment := range want {
		if !strings.Contains(windowsInstallerScript, fragment) {
			t.Fatalf("Windows recovery is missing %q", fragment)
		}
	}
	catchAt := strings.Index(windowsInstallerScript, "$OriginalError = $_")
	recoverAt := strings.LastIndex(windowsInstallerScript, "Restore-UsageUpdateFailure")
	throwAt := strings.Index(windowsInstallerScript, "throw $OriginalError")
	if catchAt < 0 || recoverAt <= catchAt || throwAt <= recoverAt {
		t.Fatalf("Windows recovery order catch=%d recover=%d throw=%d", catchAt, recoverAt, throwAt)
	}
}

func TestWindowsRecoveryCoversEveryPreBackupFailure(t *testing.T) {
	backupAt := strings.Index(windowsInstallerScript, "$BackupReady = $true")
	catchAt := strings.Index(windowsInstallerScript, "$OriginalError = $_")
	mainTryAt := strings.LastIndex(windowsInstallerScript[:backupAt], "\ntry {")
	for name, fragment := range map[string]string{
		"temporary directory": "New-Item -ItemType Directory -Path $TempDir",
		"archive extraction":  "Expand-Archive -LiteralPath $ArchivePath",
		"payload lookup":      "No executable found in Windows update archive",
	} {
		failureAt := strings.Index(windowsInstallerScript, fragment)
		if failureAt <= mainTryAt || backupAt <= failureAt || catchAt <= backupAt {
			t.Fatalf("%s is not covered: try=%d failure=%d backup=%d catch=%d", name, mainTryAt, failureAt, backupAt, catchAt)
		}
	}
}

func TestWindowsRecoveryIsBoundedAndIdempotent(t *testing.T) {
	for _, fragment := range []string{
		"$RecoveryStarted = $false",
		"if ($script:RecoveryStarted) { return }",
		"$script:RecoveryStarted = $true",
		"WaitForExit(10000)",
		"$process.Kill()",
	} {
		if !strings.Contains(windowsInstallerScript, fragment) {
			t.Fatalf("Windows bounded recovery is missing %q", fragment)
		}
	}
}

func TestShellRecoveryForceStopsStuckInstaller(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		t.Run(platform, func(t *testing.T) {
			result, elapsed, exitCode := runStuckInstallFixture(t, platform)
			if exitCode != 23 {
				t.Fatalf("failure exit = %d, want original 23", exitCode)
			}
			if elapsed >= 4*time.Second {
				t.Fatalf("recovery took %s; stuck installer was not bounded", elapsed)
			}
			if strings.Count(result, "start") != 1 {
				t.Fatalf("recovery log = %q, want one restart", result)
			}
		})
	}
}

func runStuckInstallFixture(t *testing.T, platform string) (string, time.Duration, int) {
	t.Helper()
	root := t.TempDir()
	logPath := filepath.Join(root, "recovery.log")
	t.Setenv("RECOVERY_LOG", logPath)
	t.Setenv("PATH", fakeRecoveryPath(t, root)+string(os.PathListSeparator)+os.Getenv("PATH"))
	archive := recoveryArchive(t, root, "extract")
	script, arguments, target := shellRecoveryCommand(t, root, platform, archive, true)
	body, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, script, strings.Replace(string(body), "REMAINING=100", "REMAINING=10", 1))
	writeExecutable(t, target, `#!/bin/sh
if [ "${1:-}" = "--usage-agent-install" ]; then
  exec python3 -c 'import signal,time; signal.signal(signal.SIGTERM, signal.SIG_IGN); time.sleep(6)'
fi
echo start >> "$RECOVERY_LOG"
`)
	started := time.Now()
	output, runErr := exec.Command("/bin/sh", append([]string{script}, arguments...)...).CombinedOutput()
	elapsed := time.Since(started)
	exitError, ok := runErr.(*exec.ExitError)
	if !ok {
		t.Fatalf("failure fixture error = %T %v: %s", runErr, runErr, output)
	}
	waitForRecoveryLog(t, logPath)
	result, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(result), elapsed, exitError.ExitCode()
}

func runShellRecoveryFixture(t *testing.T, platform, failure string, enabled bool) string {
	t.Helper()
	root := t.TempDir()
	logPath := filepath.Join(root, "recovery.log")
	t.Setenv("RECOVERY_LOG", logPath)
	t.Setenv("PATH", fakeRecoveryPath(t, root)+string(os.PathListSeparator)+os.Getenv("PATH"))
	archive := recoveryArchive(t, root, failure)
	script, arguments, target := shellRecoveryCommand(t, root, platform, archive, enabled)
	original, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("/bin/sh", append([]string{script}, arguments...)...)
	output, runErr := command.CombinedOutput()
	if runErr == nil {
		t.Fatalf("failure fixture unexpectedly succeeded: %s", output)
	}
	exitError, ok := runErr.(*exec.ExitError)
	if !ok {
		t.Fatalf("failure fixture error = %T %v", runErr, runErr)
	}
	wantCode := 1
	switch failure {
	case "temp":
		wantCode = 29
	case "extract":
		wantCode = 23
	}
	if exitError.ExitCode() != wantCode {
		t.Fatalf("failure exit = %d, want original %d: %s", exitError.ExitCode(), wantCode, output)
	}
	if current, err := os.ReadFile(target); err != nil || string(current) != string(original) {
		t.Fatalf("old executable changed: err=%v", err)
	}
	waitForRecoveryLog(t, logPath)
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func shellRecoveryCommand(t *testing.T, root, platform, archive string, enabled bool) (string, []string, string) {
	t.Helper()
	flag := "0"
	if enabled {
		flag = "1"
	}
	scriptBody := linuxInstallerScript
	target := filepath.Join(root, "cursorhub")
	arguments := []string{"99999999", archive, target, flag}
	if platform == "darwin" {
		scriptBody = darwinInstallerScript
		app := filepath.Join(root, "CursorHub.app")
		target = filepath.Join(app, "Contents", "MacOS", "cursorhub")
		arguments = []string{"99999999", archive, app, target, flag}
	}
	writeExecutable(t, target, `#!/bin/sh
if [ "${1:-}" = "--usage-agent-install" ]; then echo install >> "$RECOVERY_LOG"; else echo start >> "$RECOVERY_LOG"; fi
`)
	script := filepath.Join(root, platform+"-update.sh")
	writeExecutable(t, script, scriptBody)
	return script, arguments, target
}

func recoveryArchive(t *testing.T, root, failure string) string {
	t.Helper()
	archive := filepath.Join(root, "update.tar.gz")
	if failure == "extract" {
		t.Setenv("RECOVERY_EXTRACT_FAIL", "1")
	} else {
		t.Setenv("RECOVERY_EXTRACT_FAIL", "0")
	}
	if failure == "temp" {
		t.Setenv("RECOVERY_TEMP_FAIL", "1")
	} else {
		t.Setenv("RECOVERY_TEMP_FAIL", "0")
	}
	empty := filepath.Join(root, "empty")
	if err := os.MkdirAll(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("tar", "-czf", archive, "-C", empty, ".").CombinedOutput(); err != nil {
		t.Fatalf("create empty archive: %v: %s", err, output)
	}
	return archive
}

func fakeRecoveryPath(t *testing.T, root string) string {
	t.Helper()
	bin := filepath.Join(root, "bin")
	writeExecutable(t, filepath.Join(bin, "open"), `#!/bin/sh
echo start >> "$RECOVERY_LOG"
`)
	writeExecutable(t, filepath.Join(bin, "tar"), `#!/bin/sh
if [ "${RECOVERY_EXTRACT_FAIL:-0}" = "1" ] && [ "${1:-}" = "-xzf" ]; then exit 23; fi
exec /usr/bin/tar "$@"
`)
	writeExecutable(t, filepath.Join(bin, "mktemp"), `#!/bin/sh
if [ "${RECOVERY_TEMP_FAIL:-0}" = "1" ]; then exit 29; fi
exec /usr/bin/mktemp "$@"
`)
	return bin
}

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
}

func waitForRecoveryLog(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), "start") {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("recovery did not restart the old executable within 5 seconds")
}
