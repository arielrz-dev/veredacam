# Configure strictly scoped LAN-only Windows Firewall rules for Veredacam.
# Requires Administrator privileges (run once via Right-Click -> Run with PowerShell as Admin).
$ErrorActionPreference = 'Stop'

$isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).
  IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)

if (-not $isAdmin) {
  Write-Host "Solicitando permisos de Administrador para crear reglas de Firewall SOLO para tu red local..." -ForegroundColor Yellow
  Start-Process powershell.exe -Verb RunAs -ArgumentList @(
    '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', "`"$PSCommandPath`""
  )
  exit 0
}

$root = Split-Path -Parent $PSScriptRoot
$serverExe = Join-Path $root 'server\bin\veredacam-server.exe'
$mtxExe = Join-Path $root 'deploy\bin\mediamtx.exe'

# Remove old rules if re-running
Get-NetFirewallRule -DisplayName 'Veredacam*' -ErrorAction SilentlyContinue | Remove-NetFirewallRule

# Allow ONLY Private profile + LocalSubnet (never Public networks, never WAN)
New-NetFirewallRule `
  -DisplayName 'Veredacam Server HTTP/WS (LAN Only)' `
  -Direction Inbound `
  -Action Allow `
  -Protocol TCP `
  -LocalPort 8080 `
  -Program $serverExe `
  -Profile Private `
  -RemoteAddress LocalSubnet | Out-Null

New-NetFirewallRule `
  -DisplayName 'Veredacam MediaMTX RTSP (LAN Only)' `
  -Direction Inbound `
  -Action Allow `
  -Protocol TCP `
  -LocalPort 8554 `
  -Program $mtxExe `
  -Profile Private `
  -RemoteAddress LocalSubnet | Out-Null

Write-Host ""
Write-Host "Reglas de Firewall aplicadas correctamente:" -ForegroundColor Green
Write-Host "  - TCP 8080 (veredacam-server.exe): SOLO red Privada / LocalSubnet"
Write-Host "  - TCP 8554 (mediamtx.exe):         SOLO red Privada / LocalSubnet"
Write-Host "  - Puerto 8889 (WebRTC):            CERRADO externamente (solo 127.0.0.1)"
Write-Host ""
Read-Host "Presiona Enter para cerrar"
