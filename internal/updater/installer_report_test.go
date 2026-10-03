package updater

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	fixtureFromVersion = "1.2.3"
	fixtureToVersion   = "9.9.9"
)

// 安装脚本跑在应用退出之后，输出以前被丢弃：更新失败时用户只看到旧版本又起来了。
// 现在全部输出进 update.log，并留一份回执让下次启动能说明失败。
func TestShellUpdateFailureLeavesLogAndResult(t *testing.T) {
	for _, platform := range []string{"darwin", "linux"} {
		t.Run(platform, func(t *testing.T) {
			root, _ := runShellRecoveryFixtureIn(t, platform, "extract", false)
			log, err := os.ReadFile(filepath.Join(root, "update.log"))
			if err != nil {
				t.Fatalf("installer wrote no update log: %v", err)
			}
			for _, fragment := range []string{"[vibeone-update] start", "exit status=23"} {
				if !strings.Contains(string(log), fragment) {
					t.Fatalf("update log = %q, missing %q", string(log), fragment)
				}
			}
			result := readUpdateResult(t, root)
			if result.Status != "failed" || !strings.Contains(result.Error, "23") {
				t.Fatalf("update result = %+v, want a failed status carrying the exit code", result)
			}
		})
	}
}

// 提交点之后 usage agent 注册失败不得中断脚本：`|| true` 一旦掉了，set -e 会在
// open 之前退出，cleanup 又因为已提交而不回滚——用户的应用被换掉且再也起不来。
func TestDarwinCommittedUpdateSurvivesFailingUsageInstall(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("darwin bundle fixture needs PlistBuddy")
	}
	cases := map[string]string{
		"exit-nonzero": `#!/bin/sh
if [ "${1:-}" = "--usage-agent-install" ]; then echo "install $0" >> "$RECOVERY_LOG"; exit 9; fi
echo start >> "$RECOVERY_LOG"
`,
		// 注册进程赖着不走：脚本必须自己掐断它，而不是把整轮更新拖死或中止。
		"ignores-sigterm": `#!/bin/sh
if [ "${1:-}" = "--usage-agent-install" ]; then
  echo "install $0" >> "$RECOVERY_LOG"
  exec python3 -c 'import signal,time; signal.signal(signal.SIGTERM, signal.SIG_IGN); time.sleep(6)'
fi
echo start >> "$RECOVERY_LOG"
`,
	}
	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			assertCommittedUpdateIgnoresUsageInstallFailure(t, payload)
		})
	}
}

func assertCommittedUpdateIgnoresUsageInstallFailure(t *testing.T, payload string) {
	t.Helper()
	root := t.TempDir()
	logPath := filepath.Join(root, "recovery.log")
	t.Setenv("RECOVERY_LOG", logPath)
	t.Setenv("PATH", fakeRecoveryPath(t, root)+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("RECOVERY_EXTRACT_FAIL", "0")
	t.Setenv("RECOVERY_TEMP_FAIL", "0")
	t.Setenv("RECOVERY_OPEN_FAIL", "0")

	targetApp := filepath.Join(root, "VibeOne.app")
	targetExecutable := filepath.Join(targetApp, "Contents", "MacOS", "VibeOne")
	writeExecutable(t, targetExecutable, "#!/bin/sh\necho legacy >> \"$RECOVERY_LOG\"\n")
	archive := darwinPayloadArchiveWithBody(t, root, payload)

	script := filepath.Join(root, "darwin-update.sh")
	// 卡死分支的等待上限从 10s 压到 1s，测的是边界行为不是墙钟。
	writeExecutable(t, script, strings.Replace(darwinInstallerScript, "REMAINING=100", "REMAINING=10", 1))
	arguments := append([]string{script, "99999999", archive, targetApp, targetExecutable, "1"}, reportArguments(root)...)
	if output, err := exec.Command("/bin/sh", arguments...).CombinedOutput(); err != nil {
		t.Fatalf("committed update aborted on usage-agent failure: %v: %s", err, output)
	}

	waitForRecoveryLog(t, logPath)
	data, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	result := string(data)
	if strings.Count(result, "install") != 1 || strings.Count(result, "start") != 1 {
		t.Fatalf("update log = %q, want one install attempt and exactly one launch", result)
	}
	if strings.Contains(result, "legacy") {
		t.Fatalf("update log = %q, the old bundle must not be restored after the commit point", result)
	}
	installed, err := os.ReadFile(targetExecutable)
	if err != nil || string(installed) != payload {
		t.Fatalf("new payload is not in place: %v", err)
	}
	for _, entry := range readRootEntries(t, root) {
		if strings.Contains(entry, "usage-backup") {
			t.Fatalf("committed update left backup bundle %q", entry)
		}
	}
	if status := readUpdateResult(t, root).Status; status != updateResultStatusSuccess {
		t.Fatalf("update result status = %q, want success", status)
	}
}

func readRootEntries(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// Windows 侧脚本在隐藏窗口里运行，输出无人接收：必须转录到 update.log，
// 并在提交前后写出不同状态的回执。
func TestWindowsInstallerRecordsLogAndResult(t *testing.T) {
	for _, fragment := range []string{
		"[string]$LogPath,",
		"[string]$ResultPath,",
		"Start-Transcript -LiteralPath $LogPath -Append",
		"function Write-UpdateResult {",
		`Write-UpdateResult -Status "success" -ErrorText ""`,
		`Write-UpdateResult -Status "committed-with-errors"`,
		`Write-UpdateResult -Status "failed"`,
		"if ($TranscriptStarted) { try { Stop-Transcript | Out-Null } catch {} }",
	} {
		if !strings.Contains(windowsInstallerScript, fragment) {
			t.Fatalf("Windows installer visibility is missing %q", fragment)
		}
	}
	successAt := strings.Index(windowsInstallerScript, `Write-UpdateResult -Status "success"`)
	commitAt := strings.Index(windowsInstallerScript, "$UpdateCommitted = $true")
	failedAt := strings.Index(windowsInstallerScript, `Write-UpdateResult -Status "failed"`)
	restoreAt := strings.LastIndex(windowsInstallerScript, "try { Restore-UsageUpdateFailure } catch {}")
	if commitAt <= 0 || successAt <= commitAt || failedAt <= successAt || restoreAt <= failedAt {
		t.Fatalf("result ordering commit=%d success=%d failed=%d restore=%d", commitAt, successAt, failedAt, restoreAt)
	}
}

// reportArguments 拼出安装脚本的可见性参数：更新日志与回执文件。
func reportArguments(root string) []string {
	return []string{
		filepath.Join(root, "update.log"),
		filepath.Join(root, "update-result.json"),
		fixtureFromVersion,
		fixtureToVersion,
	}
}

func readUpdateResult(t *testing.T, root string) updateResult {
	t.Helper()
	result, ok := consumeUpdateResult(filepath.Join(root, "update-result.json"))
	if !ok {
		t.Fatal("installer left no update result")
	}
	if result.From != fixtureFromVersion || result.To != fixtureToVersion {
		t.Fatalf("update result versions = %s -> %s", result.From, result.To)
	}
	return result
}
