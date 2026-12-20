# Build self-contained Veredacam release artifacts (Windows portable ZIP + signed Android APK)
param(
  [string]$Version = '1.1.0'
)
$ErrorActionPreference = 'Stop'

$root = Split-Path -Parent $PSScriptRoot
$outDir = Join-Path $root 'release'
$stageDir = Join-Path $outDir "Veredacam-Windows-v$Version"
$zipPath = Join-Path $outDir "Veredacam-Windows-v$Version.zip"
$apkDst = Join-Path $outDir "Veredacam-Android-v$Version.apk"

New-Item -ItemType Directory -Force -Path $outDir | Out-Null
if (Test-Path $stageDir) { Remove-Item -Recurse -Force $stageDir }
if (Test-Path $zipPath) { Remove-Item -Force $zipPath }

# 1. Verify required built binaries exist
$serverExe = Join-Path $root 'server\bin\veredacam-server.exe'
$mtxExe = Join-Path $root 'deploy\bin\mediamtx.exe'
$detDist = Join-Path $root 'detector\dist\veredacam-detector'
$tinyModel = Join-Path $root 'detector\models\yolox_tiny.onnx'
$nanoModel = Join-Path $root 'detector\models\yolox_nano.onnx'
$releaseApk = Join-Path $root 'android-camera\app\build\outputs\apk\release\app-release.apk'

foreach ($p in @($serverExe, $mtxExe, $detDist, $tinyModel, $releaseApk)) {
  if (-not (Test-Path $p)) { throw "Required release artifact missing: $p" }
}

# 2. Assemble portable Windows folder structure
New-Item -ItemType Directory -Force -Path `
  (Join-Path $stageDir 'bin'), `
  (Join-Path $stageDir 'config'), `
  (Join-Path $stageDir 'models'), `
  (Join-Path $stageDir 'viewer'), `
  (Join-Path $stageDir 'scripts') | Out-Null

Copy-Item -Force $serverExe (Join-Path $stageDir 'bin\veredacam-server.exe')
Copy-Item -Force $mtxExe (Join-Path $stageDir 'bin\mediamtx.exe')
Copy-Item -Force (Join-Path $root 'deploy\mediamtx.yml') (Join-Path $stageDir 'config\mediamtx.yml')
Copy-Item -Recurse -Force (Join-Path $root 'viewer\*') (Join-Path $stageDir 'viewer\')
Copy-Item -Recurse -Force $detDist (Join-Path $stageDir 'detector')
Copy-Item -Force $tinyModel (Join-Path $stageDir 'models\yolox_tiny.onnx')
if (Test-Path $nanoModel) { Copy-Item -Force $nanoModel (Join-Path $stageDir 'models\yolox_nano.onnx') }
Copy-Item -Force (Join-Path $root 'docs\ACCESO_REMOTO.md') (Join-Path $stageDir 'ACCESO_REMOTO.md')

# 3. Write portable self-contained PowerShell helpers inside scripts/
@'
$ErrorActionPreference = 'Stop'
$base = Split-Path -Parent $PSScriptRoot
$logDir = Join-Path $base 'logs'
$dataDir = Join-Path $base 'data'
New-Item -ItemType Directory -Force -Path $logDir, $dataDir | Out-Null

$defaultRec = Join-Path ([Environment]::GetFolderPath('Desktop')) 'grabaciones_camara_v1'
$envFile = Join-Path $base '.env'
if (-not (Test-Path $envFile)) {
  $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
  $bytes = New-Object byte[] 32
  $rng.GetBytes($bytes)
  $secretHex = ($bytes | ForEach-Object { $_.ToString('x2') }) -join ''
  @"
VEREDACAM_ADDR=:8080
VEREDACAM_DATA_DIR=$dataDir
VEREDACAM_RECORDINGS_DIR=$defaultRec
VEREDACAM_MEDIAMTX_RTSP_PORT=8554
VEREDACAM_MEDIAMTX_WHEP_URL=http://127.0.0.1:8889
VEREDACAM_DETECTOR_SECRET=$secretHex
VEREDACAM_MODEL_PATH=$(Join-Path $base 'models\yolox_tiny.onnx')
VEREDACAM_TELEGRAM_BOT_TOKEN=
VEREDACAM_TELEGRAM_CHAT_ID=
"@ | Out-File -FilePath $envFile -Encoding utf8
  try { & icacls $envFile /inheritance:r /grant:r "$($env:USERNAME):(R,W)" | Out-Null } catch {}
}

Get-Content $envFile | ForEach-Object {
  $line = $_.Trim()
  if ($line -and -not $line.StartsWith('#') -and $line.Contains('=')) {
    $parts = $line -split '=', 2
    $k = $parts[0].Trim(); $v = $parts[1].Trim()
    if ($v) { [Environment]::SetEnvironmentVariable($k, $v, 'Process') }
  }
}

if (-not $env:VEREDACAM_DATA_DIR) { $env:VEREDACAM_DATA_DIR = $dataDir }
if (-not $env:VEREDACAM_RECORDINGS_DIR) { $env:VEREDACAM_RECORDINGS_DIR = $defaultRec }
if (-not $env:VEREDACAM_SERVER_URL) { $env:VEREDACAM_SERVER_URL = 'http://127.0.0.1:8080' }
if (-not $env:VEREDACAM_MODEL_PATH) { $env:VEREDACAM_MODEL_PATH = Join-Path $base 'models\yolox_tiny.onnx' }

$serverExe = Join-Path $base 'bin\veredacam-server.exe'
$mtxExe = Join-Path $base 'bin\mediamtx.exe'
$detExe = Join-Path $base 'detector\veredacam-detector.exe'

if (-not (Get-Process -Name 'veredacam-server' -ErrorAction SilentlyContinue)) {
  Start-Process -FilePath $serverExe `
    -ArgumentList @('-viewer-dir', (Join-Path $base 'viewer')) `
    -WorkingDirectory $base `
    -RedirectStandardOutput (Join-Path $logDir 'server.log') `
    -RedirectStandardError (Join-Path $logDir 'server.err.log') `
    -WindowStyle Hidden
  Start-Sleep -Seconds 1
}

if (-not (Get-Process -Name 'mediamtx' -ErrorAction SilentlyContinue)) {
  if (Get-Command tailscale -ErrorAction SilentlyContinue) {
    try {
      $tsIp = ((& tailscale ip -4 2>$null) | Select-Object -First 1)
      if ($tsIp -and $tsIp.Trim() -match '^100\.') { $env:MTX_WEBRTCADDITIONALHOSTS = $tsIp.Trim() }
    } catch {}
  }
  Start-Process -FilePath $mtxExe `
    -ArgumentList @((Join-Path $base 'config\mediamtx.yml')) `
    -WorkingDirectory $base `
    -RedirectStandardOutput (Join-Path $logDir 'mediamtx.log') `
    -RedirectStandardError (Join-Path $logDir 'mediamtx.err.log') `
    -WindowStyle Hidden
  Start-Sleep -Seconds 1
}

if (-not (Get-Process -Name 'veredacam-detector' -ErrorAction SilentlyContinue)) {
  Start-Process -FilePath $detExe `
    -WorkingDirectory (Join-Path $base 'detector') `
    -RedirectStandardOutput (Join-Path $logDir 'detector.log') `
    -RedirectStandardError (Join-Path $logDir 'detector.err.log') `
    -WindowStyle Hidden
}

for ($i = 0; $i -lt 12; $i++) {
  try {
    $h = Invoke-RestMethod -Uri 'http://127.0.0.1:8080/healthz' -TimeoutSec 2
    if ($h.ok) { break }
  } catch {}
  Start-Sleep -Milliseconds 400
}

$url = 'http://127.0.0.1:8080'
$browsers = @(
  "$env:ProgramFiles\Google\Chrome\Application\chrome.exe",
  "${env:ProgramFiles(x86)}\Google\Chrome\Application\chrome.exe",
  "$env:ProgramFiles\Microsoft\Edge\Application\msedge.exe",
  "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe"
)
$browser = $browsers | Where-Object { Test-Path $_ } | Select-Object -First 1
if ($browser) { Start-Process -FilePath $browser -ArgumentList @("--app=$url") } else { Start-Process $url }
'@ | Out-File -FilePath (Join-Path $stageDir 'scripts\start.ps1') -Encoding utf8

@'
$ErrorActionPreference = 'SilentlyContinue'
Get-Process -Name 'veredacam-server' | Stop-Process -Force
Get-Process -Name 'mediamtx' | Stop-Process -Force
Get-Process -Name 'veredacam-detector' | Stop-Process -Force
Write-Host "Veredacam detenido limpiamente." -ForegroundColor Yellow
'@ | Out-File -FilePath (Join-Path $stageDir 'scripts\stop.ps1') -Encoding utf8

@'
$ErrorActionPreference = 'Stop'
$base = Split-Path -Parent $PSScriptRoot
$dataDir = Join-Path $base 'data'
New-Item -ItemType Directory -Force -Path $dataDir | Out-Null

Write-Host "=== Configuracion inicial de Veredacam ===" -ForegroundColor Cyan
Write-Host ""
$env:VEREDACAM_DATA_DIR = $dataDir
$pass = Read-Host "Elegi tu contrasena de acceso al monitor (minimo 8 caracteres; Enter para mantener 'veredacam1234')"
if ($pass -and $pass.Length -ge 8) {
  & (Join-Path $base 'bin\veredacam-server.exe') --reset-password $pass
  Write-Host "Contrasena guardada con Argon2id." -ForegroundColor Green
}

# Create Desktop shortcut
$desktop = [Environment]::GetFolderPath('Desktop')
$lnkPath = Join-Path $desktop 'Veredacam.lnk'
$wsh = New-Object -ComObject WScript.Shell
$sc = $wsh.CreateShortcut($lnkPath)
$sc.TargetPath = 'powershell.exe'
$sc.Arguments = "-NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File `"$(Join-Path $base 'scripts\start.ps1')`""
$sc.WorkingDirectory = $base
$sc.Description = 'Abrir monitor multicamara Veredacam'
$sc.IconLocation = '%SystemRoot%\System32\SHELL32.dll,238'
$sc.Save()
Write-Host "Acceso directo creado en el Escritorio: $lnkPath" -ForegroundColor Green

$askFw = Read-Host "Configurar Firewall de Windows SOLO para tu Wi-Fi local (recomendado)? (S/N)"
if ($askFw -match '^[sSyY]') {
  Start-Process powershell.exe -Verb RunAs -ArgumentList @(
    '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', "`"$(Join-Path $base 'scripts\firewall-lan.ps1')`""
  )
}
Write-Host ""
Write-Host "Listo! Ya podes abrir Veredacam desde el icono de tu Escritorio." -ForegroundColor Green
Read-Host "Presiona Enter para cerrar"
'@ | Out-File -FilePath (Join-Path $stageDir 'scripts\setup.ps1') -Encoding utf8

@'
$ErrorActionPreference = 'Stop'
$base = Split-Path -Parent $PSScriptRoot
$serverExe = Join-Path $base 'bin\veredacam-server.exe'
$mtxExe = Join-Path $base 'bin\mediamtx.exe'
Get-NetFirewallRule -DisplayName 'Veredacam*' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName 'Veredacam Server HTTP/WS (LAN Only)' -Direction Inbound -Action Allow -Protocol TCP -LocalPort 8080 -Program $serverExe -Profile Private -RemoteAddress LocalSubnet | Out-Null
New-NetFirewallRule -DisplayName 'Veredacam MediaMTX RTSP (LAN Only)' -Direction Inbound -Action Allow -Protocol TCP -LocalPort 8554 -Program $mtxExe -Profile Private -RemoteAddress LocalSubnet | Out-Null
Write-Host "Firewall configurado SOLO para red local privada (LocalSubnet)." -ForegroundColor Green
Read-Host "Presiona Enter para cerrar"
'@ | Out-File -FilePath (Join-Path $stageDir 'scripts\firewall-lan.ps1') -Encoding utf8

@'
$ErrorActionPreference = 'Stop'
$base = Split-Path -Parent $PSScriptRoot
$serverExe = Join-Path $base 'bin\veredacam-server.exe'
$mtxExe = Join-Path $base 'bin\mediamtx.exe'
Get-NetFirewallRule -DisplayName 'Veredacam Tailscale*' -ErrorAction SilentlyContinue | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName 'Veredacam Tailscale Server HTTP/WS' -Direction Inbound -Action Allow -Protocol TCP -LocalPort 8080 -Program $serverExe -RemoteAddress '100.64.0.0/10' | Out-Null
New-NetFirewallRule -DisplayName 'Veredacam Tailscale WebRTC Media' -Direction Inbound -Action Allow -Protocol UDP -LocalPort 8189 -Program $mtxExe -RemoteAddress '100.64.0.0/10' | Out-Null
Write-Host "Firewall habilitado SOLO para tu VPN Tailscale (100.64.0.0/10)." -ForegroundColor Green
Read-Host "Presiona Enter para cerrar"
'@ | Out-File -FilePath (Join-Path $stageDir 'scripts\firewall-tailscale.ps1') -Encoding utf8

# 4. Friendly double-click .bat wrappers at root of the portable ZIP
"@echo off`r`npowershell.exe -NoProfile -ExecutionPolicy Bypass -File `"%~dp0scripts\setup.ps1`"`r`n" | Out-File -FilePath (Join-Path $stageDir '1_Configurar_y_Crear_Acceso_Directo.bat') -Encoding ascii
"@echo off`r`npowershell.exe -NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File `"%~dp0scripts\start.ps1`"`r`n" | Out-File -FilePath (Join-Path $stageDir 'Iniciar_Veredacam.bat') -Encoding ascii
"@echo off`r`npowershell.exe -NoProfile -ExecutionPolicy Bypass -File `"%~dp0scripts\stop.ps1`"`r`npause`r`n" | Out-File -FilePath (Join-Path $stageDir 'Detener_Veredacam.bat') -Encoding ascii
"@echo off`r`npowershell.exe -NoProfile -ExecutionPolicy Bypass -Command `"Start-Process powershell.exe -Verb RunAs -ArgumentList '-NoProfile -ExecutionPolicy Bypass -File \""%~dp0scripts\firewall-tailscale.ps1\""'`"`r`n" | Out-File -FilePath (Join-Path $stageDir 'Habilitar_Acceso_Remoto_Tailscale.bat') -Encoding ascii

@"
VEREDACAM v$Version - GUIA RAPIDA (SIN PROGRAMAR)
=================================================

1. Descomprime esta carpeta donde quieras dejarla fija (por ejemplo C:\Veredacam).
2. Hace doble clic en:  1_Configurar_y_Crear_Acceso_Directo.bat
   - Elegi tu contrasena de ingreso.
   - Crea el icono "Veredacam" en tu Escritorio.
   - Configura el Firewall SOLO para tu Wi-Fi domestico.
3. Abre "Veredacam" desde el Escritorio (o con Iniciar_Veredacam.bat).
4. En cada celular Android viejo (Android 8.0+):
   - Instala Veredacam-Android-v$Version.apk
   - Toca "Escanear QR desde la PC" y apunta al codigo QR del monitor.
   - Toca "Iniciar camara" y apaga la pantalla del celular.
5. Las grabaciones automaticas .mp4 con sonido se guardan en:
   Escritorio\grabaciones_camara_v1

Para PCs viejas o muy livianas: edita .env y cambia yolox_tiny.onnx por yolox_nano.onnx.
Para ver las camaras desde fuera de casa sin abrir puertos: lee ACCESO_REMOTO.md.
"@ | Out-File -FilePath (Join-Path $stageDir 'LEEME.txt') -Encoding utf8

# 5. Compress ZIP and copy signed APK
Write-Host "Compressing $zipPath ..."
Compress-Archive -Path "$stageDir\*" -DestinationPath $zipPath -CompressionLevel Optimal -Force
Copy-Item -Force $releaseApk $apkDst

Write-Host "=== RELEASE ARTIFACTS READY ===" -ForegroundColor Green
Get-Item $zipPath, $apkDst | Select-Object Name, @{Name='SizeMB';Expression={[math]::Round($_.Length/1MB, 2)}} | Format-Table -AutoSize
