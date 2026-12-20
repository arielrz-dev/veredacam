# Launch Veredacam full stack cleanly (idempotent, user-level, app-mode window)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$logDir = Join-Path $root 'logs'
New-Item -ItemType Directory -Force -Path $logDir | Out-Null

$defaultRecordingsDir = Join-Path ([Environment]::GetFolderPath('Desktop')) 'grabaciones_camara_v1'
# Auto-create deploy/.env with random 32-byte detector secret on first run and lock NTFS ACL
$envFile = Join-Path $PSScriptRoot '.env'
if (-not (Test-Path $envFile)) {
  $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
  $bytes = New-Object byte[] 32
  $rng.GetBytes($bytes)
  $secretHex = ($bytes | ForEach-Object { $_.ToString('x2') }) -join ''
  @"
VEREDACAM_ADDR=:8080
VEREDACAM_DATA_DIR=$(Join-Path $root 'data')
VEREDACAM_RECORDINGS_DIR=$defaultRecordingsDir
VEREDACAM_MEDIAMTX_RTSP_PORT=8554
VEREDACAM_MEDIAMTX_WHEP_URL=http://127.0.0.1:8889
VEREDACAM_DETECTOR_SECRET=$secretHex
VEREDACAM_TELEGRAM_BOT_TOKEN=
VEREDACAM_TELEGRAM_CHAT_ID=
"@ | Out-File -FilePath $envFile -Encoding utf8
  # Restrict .env permissions to current user only
  try {
    & icacls $envFile /inheritance:r /grant:r "$($env:USERNAME):(R,W)" | Out-Null
  } catch {}
}

# Load .env into current process environment
Get-Content $envFile | ForEach-Object {
  $line = $_.Trim()
  if ($line -and -not $line.StartsWith('#') -and $line.Contains('=')) {
    $parts = $line -split '=', 2
    $k = $parts[0].Trim()
    $v = $parts[1].Trim()
    if ($v) { [Environment]::SetEnvironmentVariable($k, $v, 'Process') }
  }
}

if (-not $env:VEREDACAM_DATA_DIR) { $env:VEREDACAM_DATA_DIR = Join-Path $root 'data' }
if (-not $env:VEREDACAM_RECORDINGS_DIR) { $env:VEREDACAM_RECORDINGS_DIR = $defaultRecordingsDir }
if (-not $env:VEREDACAM_SERVER_URL) { $env:VEREDACAM_SERVER_URL = 'http://127.0.0.1:8080' }

$serverExe = Join-Path $root 'server\bin\veredacam-server.exe'
$mtxExe = Join-Path $root 'deploy\bin\mediamtx.exe'
$pyExe = Join-Path $root 'detector\.venv\Scripts\python.exe'
$detScript = Join-Path $root 'detector\main.py'

# 1. Go Control Server (only start if not already running)
if (-not (Get-Process -Name 'veredacam-server' -ErrorAction SilentlyContinue)) {
  Start-Process -FilePath $serverExe `
    -ArgumentList @('-viewer-dir', (Join-Path $root 'viewer')) `
    -WorkingDirectory (Join-Path $root 'server') `
    -RedirectStandardOutput (Join-Path $logDir 'server.log') `
    -RedirectStandardError (Join-Path $logDir 'server.err.log') `
    -WindowStyle Hidden
  Start-Sleep -Seconds 1
}

# 2. MediaMTX (only start if not already running; auto-advertise Tailscale IP for remote WebRTC if installed)
if (-not (Get-Process -Name 'mediamtx' -ErrorAction SilentlyContinue)) {
  if (Get-Command tailscale -ErrorAction SilentlyContinue) {
    try {
      $tsIp = ((& tailscale ip -4 2>$null) | Select-Object -First 1)
      if ($tsIp -and $tsIp.Trim() -match '^100\.') {
        $env:MTX_WEBRTCADDITIONALHOSTS = $tsIp.Trim()
      }
    } catch {}
  }
  Start-Process -FilePath $mtxExe `
    -ArgumentList @((Join-Path $root 'deploy\mediamtx.yml')) `
    -WorkingDirectory $root `
    -RedirectStandardOutput (Join-Path $logDir 'mediamtx.log') `
    -RedirectStandardError (Join-Path $logDir 'mediamtx.err.log') `
    -WindowStyle Hidden
  Start-Sleep -Seconds 1
}

# 3. Python Detector + MP4 Recorder (only start if not already running)
$detRunning = Get-CimInstance Win32_Process -Filter "Name='python.exe'" |
  Where-Object { $_.CommandLine -like '*detector\main.py*' }
if (-not $detRunning) {
  Start-Process -FilePath $pyExe `
    -ArgumentList @($detScript) `
    -WorkingDirectory (Join-Path $root 'detector') `
    -RedirectStandardOutput (Join-Path $logDir 'detector.log') `
    -RedirectStandardError (Join-Path $logDir 'detector.err.log') `
    -WindowStyle Hidden
}

# Wait briefly for HTTP healthz
for ($i = 0; $i -lt 10; $i++) {
  try {
    $h = Invoke-RestMethod -Uri 'http://127.0.0.1:8080/healthz' -TimeoutSec 2
    if ($h.ok) { break }
  } catch {}
  Start-Sleep -Milliseconds 400
}

# 4. Open viewer in clean desktop app window (Chrome or Edge --app mode)
$url = 'http://127.0.0.1:8080'
$browsers = @(
  "$env:ProgramFiles\Google\Chrome\Application\chrome.exe",
  "${env:ProgramFiles(x86)}\Google\Chrome\Application\chrome.exe",
  "$env:ProgramFiles\Microsoft\Edge\Application\msedge.exe",
  "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe"
)
$browser = $browsers | Where-Object { Test-Path $_ } | Select-Object -First 1
if ($browser) {
  Start-Process -FilePath $browser -ArgumentList @("--app=$url")
} else {
  Start-Process $url
}
