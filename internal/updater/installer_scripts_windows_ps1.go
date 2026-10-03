package updater

const windowsInstallerScript = `param(
  [int]$PidToWait,
  [string]$ArchivePath,
  [string]$TargetExecutable,
  [int]$UsageAgentEnabled,
  [string]$LogPath,
  [string]$ResultPath,
  [string]$FromVersion,
  [string]$ToVersion
)

$ErrorActionPreference = "Stop"
# 脚本在应用退出之后才运行，控制台窗口是隐藏的：不转录就没有任何失败线索。
$TranscriptStarted = $false
if ($LogPath) {
  try {
    Start-Transcript -LiteralPath $LogPath -Append | Out-Null
    $TranscriptStarted = $true
  } catch {}
}

function Write-UpdateResult {
  param([string]$Status, [string]$ErrorText)
  if (-not $ResultPath) { return }
  try {
    $payload = [ordered]@{
      from = $FromVersion
      to = $ToVersion
      status = $Status
      error = $ErrorText
      at = (Get-Date).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ")
    }
    Set-Content -LiteralPath $ResultPath -Value ($payload | ConvertTo-Json -Compress) -Encoding UTF8
  } catch {}
}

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
  $TempDir = Join-Path ([System.IO.Path]::GetTempPath()) ("vibeone-update-" + [System.Guid]::NewGuid().ToString("N"))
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
  # VIBEONE_USAGE_REPLACE
  Copy-Item -LiteralPath $PayloadExecutable.FullName -Destination $TargetExecutable -Force
  Invoke-UsageAgentInstall
  # VIBEONE_USAGE_START
  Start-Process -FilePath $TargetExecutable
  $UpdateCommitted = $true
  Write-UpdateResult -Status "success" -ErrorText ""
} catch {
  $OriginalError = $_
  if ($UpdateCommitted) {
    Write-UpdateResult -Status "committed-with-errors" -ErrorText $OriginalError.ToString()
  } else {
    Write-UpdateResult -Status "failed" -ErrorText $OriginalError.ToString()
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
  if ($TranscriptStarted) { try { Stop-Transcript | Out-Null } catch {} }
}
`
