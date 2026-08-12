[CmdletBinding()]
param(
  [Parameter(Mandatory = $true)][string]$Binary,
  [Parameter(Mandatory = $true)][string]$Evidence,
  [switch]$Cleanup
)

$ErrorActionPreference = 'Stop'
$checks = [System.Collections.Generic.List[object]]::new()
$started = Get-Date
$agent = $null
$ui = $null

function Add-Check([string]$Name, [scriptblock]$Action) {
  try {
    & $Action
    $checks.Add([ordered]@{ name = $Name; status = 'pass'; error = '' })
  } catch {
    $checks.Add([ordered]@{ name = $Name; status = 'fail'; error = $_.Exception.Message })
  }
}

function Require([bool]$Value, [string]$Message) {
  if (-not $Value) { throw $Message }
}

function Current-UserSID {
  return [System.Security.Principal.WindowsIdentity]::GetCurrent().User.Value
}

function Owner-SID([string]$Owner) {
  if ($Owner -match '^S-1-') { return $Owner }
  return ([System.Security.Principal.NTAccount]::new($Owner)).Translate([System.Security.Principal.SecurityIdentifier]).Value
}

function Assert-CurrentUserOnlyAcl([string]$Path, [string]$Label) {
  $acl = Get-Acl -LiteralPath $Path
  $sid = Current-UserSID
  Require ((Owner-SID $acl.Owner) -eq $sid) "$Label owner is not the current user"
  $broad = @($acl.Access | Where-Object {
    $_.AccessControlType -eq 'Allow' -and $_.IdentityReference.Value -ne $sid
  })
  Require ($broad.Count -eq 0) "$Label grants another principal: $($broad.IdentityReference -join ', ')"
}

function Current-UsagePipe {
  $bytes = [Security.Cryptography.SHA256]::Create().ComputeHash([Text.Encoding]::UTF8.GetBytes((Current-UserSID)))
  $suffix = ([BitConverter]::ToString($bytes[0..7])).Replace('-', '').ToLowerInvariant()
  return "cursorhub-usage-$suffix"
}

function Start-ProcessWithHome([string]$Executable, [string]$Arguments, [string]$Home) {
  $info = [Diagnostics.ProcessStartInfo]::new()
  $info.FileName = $Executable
  $info.Arguments = $Arguments
  $info.UseShellExecute = $false
  $info.CreateNoWindow = $true
  $info.WorkingDirectory = $script:repoRoot
  $info.Environment['HOME'] = $Home
  $info.Environment['USERPROFILE'] = $Home
  return [Diagnostics.Process]::Start($info)
}

function Stop-ProcessQuietly($Process) {
  if ($null -eq $Process -or $Process.HasExited) { return }
  $Process.Kill()
  $Process.WaitForExit(5000)
}

function Wait-ForPath([string]$Path, [int]$TimeoutMS) {
  $deadline = [Environment]::TickCount64 + $TimeoutMS
  while ([Environment]::TickCount64 -lt $deadline) {
    if (Test-Path -LiteralPath $Path) { return }
    Start-Sleep -Milliseconds 100
  }
  throw "timed out waiting for $Path"
}

function Wait-ForUsagePipe([int]$TimeoutMS) {
  $deadline = [Environment]::TickCount64 + $TimeoutMS
  while ([Environment]::TickCount64 -lt $deadline) {
    $client = [IO.Pipes.NamedPipeClientStream]::new('.', (Current-UsagePipe), [IO.Pipes.PipeDirection]::InOut)
    try {
      $client.Connect(250)
      if ($client.IsConnected) { return }
    } catch {} finally {
      $client.Dispose()
    }
    Start-Sleep -Milliseconds 100
  }
  throw 'timed out connecting to current-user usage named pipe'
}

function Invoke-GoTest([string]$Package, [string]$Pattern) {
  Push-Location $script:repoRoot
  try {
    & go test $Package '-count=1' '-run' $Pattern | Out-Host
    if ($LASTEXITCODE -ne 0) { throw "go test $Package failed" }
  } finally {
    Pop-Location
  }
}

function New-LongHome([string]$Base) {
  $home = $Base
  for ($index = 0; $index -lt 12; $index++) {
    $home = Join-Path $home ('segment-' + ('x' * 24))
  }
  New-Item -ItemType Directory -Force -Path $home | Out-Null
  Require ($home.Length -gt 260) 'long-path fixture did not exceed 260 characters'
  return $home
}

$repoRoot = Split-Path -Parent $PSScriptRoot
$binaryPath = [IO.Path]::GetFullPath($Binary)
$evidencePath = [IO.Path]::GetFullPath($Evidence)
$evidenceDirectory = Split-Path -Parent $evidencePath
New-Item -ItemType Directory -Force -Path $evidenceDirectory | Out-Null
$sandboxBase = Join-Path $evidenceDirectory "usage-native-home-$PID"
$sandboxHome = New-LongHome $sandboxBase
$usageRoot = Join-Path $sandboxHome '.cursorhub\data\usage'
$databasePath = Join-Path $usageRoot 'usage.db'

Add-Check 'repo-root' { Require (Test-Path -LiteralPath (Join-Path $repoRoot 'go.mod') -PathType Leaf) "repo root is invalid: $repoRoot" }
Add-Check 'binary-exists' { Require (Test-Path -LiteralPath $binaryPath -PathType Leaf) "binary is missing: $binaryPath" }

try {
  Add-Check 'agent-starts-without-ui' {
    $script:agent = Start-ProcessWithHome $binaryPath '--usage-agent' $sandboxHome
    Start-Sleep -Milliseconds 1200
    Require (-not $script:agent.HasExited) 'usage agent exited during startup'
  }
  Add-Check 'long-path-agent-storage' {
    Wait-ForPath $databasePath 5000
    Require (Test-Path -LiteralPath $databasePath -PathType Leaf) 'agent did not create SQLite database under long home'
  }
  Add-Check 'owner-dacl-and-token' {
    Wait-ForPath (Join-Path $usageRoot 'ipc.token') 5000
    Assert-CurrentUserOnlyAcl $usageRoot 'usage root'
    Assert-CurrentUserOnlyAcl (Join-Path $usageRoot 'ipc.token') 'IPC token'
  }
  Add-Check 'named-pipe-current-user-dacl' {
    Wait-ForUsagePipe 5000
    Assert-CurrentUserOnlyAcl ("\\.\pipe\" + (Current-UsagePipe)) 'usage named pipe'
  }
  Add-Check 'wal-shm-open-and-reopen' {
    Wait-ForPath (Join-Path $usageRoot 'usage.db-wal') 5000
    Wait-ForPath (Join-Path $usageRoot 'usage.db-shm') 5000
    Stop-ProcessQuietly $script:agent
    $script:agent = Start-ProcessWithHome $binaryPath '--usage-agent' $sandboxHome
    Start-Sleep -Milliseconds 1200
    Require (-not $script:agent.HasExited) 'usage agent could not reopen WAL database'
    Wait-ForUsagePipe 5000
  }
  Add-Check 'shared-os-lock' { Invoke-GoTest './internal/usage/agent' 'TestLeader' }
  Add-Check 'ui-exit-keeps-agent-running' {
    $script:ui = Start-ProcessWithHome $binaryPath '' $sandboxHome
    Start-Sleep -Milliseconds 1200
    Stop-ProcessQuietly $script:ui
    Require (-not $script:agent.HasExited) 'UI exit stopped the independent usage agent'
    Wait-ForUsagePipe 5000
  }
} finally {
  Stop-ProcessQuietly $script:ui
  Stop-ProcessQuietly $script:agent
}

if ($Cleanup) {
  Add-Check 'task-lifecycle-install' {
    $savedHome = $env:HOME; $savedProfile = $env:USERPROFILE
    try {
      $env:HOME = $sandboxHome; $env:USERPROFILE = $sandboxHome
      & $binaryPath --usage-agent-install | Out-Host
      Require ($LASTEXITCODE -eq 0) 'usage-agent install failed'
      & schtasks.exe /Query /TN '\CursorHub\UsageAgent' | Out-Null
      Require ($LASTEXITCODE -eq 0) 'usage task was not registered'
    } finally {
      $env:HOME = $savedHome; $env:USERPROFILE = $savedProfile
    }
  }
  Add-Check 'task-lifecycle-uninstall-preserves-facts' {
    $savedHome = $env:HOME; $savedProfile = $env:USERPROFILE
    try {
      $env:HOME = $sandboxHome; $env:USERPROFILE = $sandboxHome
      & $binaryPath --usage-agent-uninstall | Out-Host
      Require ($LASTEXITCODE -eq 0) 'usage-agent uninstall failed'
      & schtasks.exe /Query /TN '\CursorHub\UsageAgent' 2>$null | Out-Null
      Require ($LASTEXITCODE -ne 0) 'usage task remains after uninstall'
      Require (Test-Path -LiteralPath $databasePath -PathType Leaf) 'uninstall removed usage database'
      Require (Test-Path -LiteralPath (Join-Path $usageRoot 'blobs') -PathType Container) 'uninstall removed usage blob store'
    } finally {
      $env:HOME = $savedHome; $env:USERPROFILE = $savedProfile
    }
  }
  Add-Check 'delete-facts-fts-cas-gc' { Invoke-GoTest './internal/usage/store' 'TestDelete' }
  Add-Check 'cleanup-removes-sandbox' {
    Remove-Item -LiteralPath $sandboxBase -Recurse -Force
    Require (-not (Test-Path -LiteralPath $sandboxBase)) 'cleanup left the sandbox directory'
  }
}

$result = [ordered]@{
  schemaVersion = 2; platform = 'windows'; repoRoot = $repoRoot; binary = $binaryPath
  usageRoot = $usageRoot; startedAt = $started.ToUniversalTime().ToString('o')
  completedAt = (Get-Date).ToUniversalTime().ToString('o'); checks = $checks
}
$result | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath $evidencePath -Encoding utf8
if ($checks | Where-Object { $_.status -ne 'pass' }) { exit 1 }
