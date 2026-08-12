package updater

const darwinInstallerScript = `#!/bin/sh
set -eu

PID_TO_WAIT="$1"
ARCHIVE_PATH="$2"
TARGET_APP="$3"
TARGET_EXECUTABLE="$4"
USAGE_AGENT_ENABLED="$5"
TMP_DIR=""
BACKUP_APP="${TARGET_APP}.usage-backup.$$"
UPDATE_COMMITTED=0
BACKUP_READY=0

run_usage_install() {
  "$TARGET_EXECUTABLE" --usage-agent-install &
  INSTALL_PID=$!
  REMAINING=100
  while kill -0 "$INSTALL_PID" 2>/dev/null; do
    if [ "$REMAINING" -eq 0 ]; then
      kill -9 "$INSTALL_PID" 2>/dev/null || true
      return 1
    fi
    REMAINING=$((REMAINING - 1))
    sleep 0.1
  done
  wait "$INSTALL_PID"
}

restore_usage_and_restart() {
  if [ "$BACKUP_READY" -eq 1 ] && [ -d "$BACKUP_APP" ]; then
    rm -rf "$TARGET_APP" || true
    if mv "$BACKUP_APP" "$TARGET_APP"; then
      BACKUP_READY=0
    else
      return
    fi
  fi
  if [ -x "$TARGET_EXECUTABLE" ]; then
    if [ "$USAGE_AGENT_ENABLED" -eq 1 ]; then
      run_usage_install || true
    fi
    open "$TARGET_APP" || true
  fi
}

cleanup() {
  STATUS="$?"
  trap - EXIT
  set +e
  if [ "$STATUS" -ne 0 ] && [ "$UPDATE_COMMITTED" -eq 0 ]; then
    restore_usage_and_restart
  fi
  if [ "$STATUS" -eq 0 ]; then
    rm -rf "$BACKUP_APP"
  fi
  if [ -n "$TMP_DIR" ]; then
    rm -rf "$TMP_DIR"
  fi
  rm -f "$ARCHIVE_PATH"
  rm -f "$0"
  exit "$STATUS"
}

trap cleanup EXIT

TMP_DIR="$(mktemp -d)"

while kill -0 "$PID_TO_WAIT" 2>/dev/null; do
  sleep 1
done

tar -xzf "$ARCHIVE_PATH" -C "$TMP_DIR"

EXTRACTED_APP="$(find "$TMP_DIR" -maxdepth 1 -type d -name '*.app' | head -n 1)"
if [ -z "$EXTRACTED_APP" ]; then
  echo "No .app bundle found in archive" >&2
  exit 1
fi

mv "$TARGET_APP" "$BACKUP_APP"
BACKUP_READY=1
# CURSORHUB_USAGE_REPLACE
mv "$EXTRACTED_APP" "$TARGET_APP"
if [ "$USAGE_AGENT_ENABLED" -eq 1 ]; then
  run_usage_install
fi
# CURSORHUB_USAGE_START
open "$TARGET_APP"
UPDATE_COMMITTED=1
`

const windowsInstallerScript = `param(
  [int]$PidToWait,
  [string]$ArchivePath,
  [string]$TargetExecutable,
  [int]$UsageAgentEnabled
)

$ErrorActionPreference = "Stop"
$TargetDir = $null
$TempDir = $null
$BackupExecutable = $null
$UpdateCommitted = $false
$BackupReady = $false
$PreserveBackup = $false
$RecoveryStarted = $false

function Invoke-UsageAgentInstall {
  if ($UsageAgentEnabled -ne 1) { return }
  $process = Start-Process -FilePath $TargetExecutable -ArgumentList '--usage-agent-install' -PassThru
  if (-not $process.WaitForExit(10000)) {
    $process.Kill()
    throw 'Usage agent reinstall timed out'
  }
  if ($process.ExitCode -ne 0) { throw "Usage agent reinstall failed with exit code $($process.ExitCode)" }
}

function Restore-UsageUpdateFailure {
  if ($script:RecoveryStarted) { return }
  $script:RecoveryStarted = $true
  if ($BackupReady -and (Test-Path -LiteralPath $BackupExecutable)) {
    try {
      Copy-Item -LiteralPath $BackupExecutable -Destination $TargetExecutable -Force
    } catch {
      $script:PreserveBackup = $true
    }
  }
  if (Test-Path -LiteralPath $TargetExecutable -PathType Leaf) {
    try { Invoke-UsageAgentInstall } catch {}
    try { Start-Process -FilePath $TargetExecutable } catch {}
  }
}

try {
  $TargetDir = Split-Path -Parent $TargetExecutable
  $TempDir = Join-Path ([System.IO.Path]::GetTempPath()) ("cursorhub-update-" + [System.Guid]::NewGuid().ToString("N"))
  $BackupExecutable = "$TargetExecutable.usage-backup.$PID.$([System.Guid]::NewGuid().ToString('N'))"
  New-Item -ItemType Directory -Path $TempDir | Out-Null

  while (Get-Process -Id $PidToWait -ErrorAction SilentlyContinue) {
    Start-Sleep -Seconds 1
  }

  Expand-Archive -LiteralPath $ArchivePath -DestinationPath $TempDir -Force
  $ExtractedExecutables = @(Get-ChildItem -LiteralPath $TempDir -File | Where-Object { $_.Extension -ieq ".exe" })
  if ($ExtractedExecutables.Count -eq 0) {
    throw "No executable found in Windows update archive"
  }

  $TargetExecutableName = [System.IO.Path]::GetFileName($TargetExecutable)
  $PayloadExecutable = $ExtractedExecutables | Where-Object { $_.Name -ieq $TargetExecutableName } | Select-Object -First 1
  if ($null -eq $PayloadExecutable) {
    $PayloadExecutable = $ExtractedExecutables[0]
  }

  Copy-Item -LiteralPath $TargetExecutable -Destination $BackupExecutable -Force
  $BackupReady = $true
  Get-ChildItem -LiteralPath $TempDir -Force | ForEach-Object {
    if ($_.PSIsContainer) {
      Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $TargetDir $_.Name) -Recurse -Force
    } elseif ($_.Extension -ine ".exe") {
      Copy-Item -LiteralPath $_.FullName -Destination (Join-Path $TargetDir $_.Name) -Force
    }
  }
  # CURSORHUB_USAGE_REPLACE
  Copy-Item -LiteralPath $PayloadExecutable.FullName -Destination $TargetExecutable -Force
  Invoke-UsageAgentInstall
  # CURSORHUB_USAGE_START
  Start-Process -FilePath $TargetExecutable
  $UpdateCommitted = $true
} catch {
  $OriginalError = $_
  if (-not $UpdateCommitted) {
    try { Restore-UsageUpdateFailure } catch {}
  }
  throw $OriginalError
} finally {
  if ($ArchivePath) { Remove-Item -LiteralPath $ArchivePath -Force -ErrorAction SilentlyContinue }
  if ($TempDir) { Remove-Item -LiteralPath $TempDir -Recurse -Force -ErrorAction SilentlyContinue }
  if ($BackupExecutable -and -not $PreserveBackup) {
    Remove-Item -LiteralPath $BackupExecutable -Force -ErrorAction SilentlyContinue
  }
  Remove-Item -LiteralPath $MyInvocation.MyCommand.Path -Force -ErrorAction SilentlyContinue
}
`

const linuxInstallerScript = `#!/bin/sh
set -eu

PID_TO_WAIT="$1"
ARCHIVE_PATH="$2"
TARGET_EXECUTABLE="$3"
USAGE_AGENT_ENABLED="$4"
TARGET_DIR=""
TMP_DIR=""
REPLACEMENT_PATH="${TARGET_EXECUTABLE}.new"
BACKUP_PATH="${TARGET_EXECUTABLE}.usage-backup.$$"
UPDATE_COMMITTED=0
BACKUP_READY=0

run_usage_install() {
  "$TARGET_EXECUTABLE" --usage-agent-install &
  INSTALL_PID=$!
  REMAINING=100
  while kill -0 "$INSTALL_PID" 2>/dev/null; do
    if [ "$REMAINING" -eq 0 ]; then
      kill -9 "$INSTALL_PID" 2>/dev/null || true
      return 1
    fi
    REMAINING=$((REMAINING - 1))
    sleep 0.1
  done
  wait "$INSTALL_PID"
}

restore_usage_and_restart() {
  if [ "$BACKUP_READY" -eq 1 ] && [ -f "$BACKUP_PATH" ]; then
    if mv -f "$BACKUP_PATH" "$TARGET_EXECUTABLE"; then
      BACKUP_READY=0
    else
      return
    fi
  fi
  if [ -x "$TARGET_EXECUTABLE" ]; then
    if [ "$USAGE_AGENT_ENABLED" -eq 1 ]; then
      run_usage_install || true
    fi
    cd "$TARGET_DIR" || true
    nohup "$TARGET_EXECUTABLE" >/dev/null 2>&1 &
  fi
}

cleanup() {
  STATUS="$?"
  trap - EXIT
  set +e
  if [ "$STATUS" -ne 0 ] && [ "$UPDATE_COMMITTED" -eq 0 ]; then
    restore_usage_and_restart
  fi
  if [ "$STATUS" -eq 0 ]; then
    rm -f "$BACKUP_PATH"
  fi
  if [ -n "$TMP_DIR" ]; then
    rm -rf "$TMP_DIR"
  fi
  rm -f "$ARCHIVE_PATH"
  rm -f "$REPLACEMENT_PATH"
  rm -f "$0"
  exit "$STATUS"
}

trap cleanup EXIT

TARGET_DIR="$(dirname "$TARGET_EXECUTABLE")"
TMP_DIR="$(mktemp -d)"

while kill -0 "$PID_TO_WAIT" 2>/dev/null; do
  sleep 1
done

tar -xzf "$ARCHIVE_PATH" -C "$TMP_DIR"

EXTRACTED_EXECUTABLE="$(find "$TMP_DIR" -maxdepth 1 -type f | head -n 1)"
if [ -z "$EXTRACTED_EXECUTABLE" ]; then
  echo "No executable found in Linux update archive" >&2
  exit 1
fi

cp "$EXTRACTED_EXECUTABLE" "$REPLACEMENT_PATH"
chmod +x "$REPLACEMENT_PATH"
cp "$TARGET_EXECUTABLE" "$BACKUP_PATH"
BACKUP_READY=1
# CURSORHUB_USAGE_REPLACE
mv -f "$REPLACEMENT_PATH" "$TARGET_EXECUTABLE"
chmod +x "$TARGET_EXECUTABLE"
if [ "$USAGE_AGENT_ENABLED" -eq 1 ]; then
  run_usage_install
fi
cd "$TARGET_DIR"
# CURSORHUB_USAGE_START
nohup "$TARGET_EXECUTABLE" >/dev/null 2>&1 &
UPDATE_COMMITTED=1
`
