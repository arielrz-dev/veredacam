# Enable secure remote access over Tailscale VPN (100.64.0.0/10) without opening router ports.
# Requires Administrator privileges (run once).
$ErrorActionPreference = 'Stop'

$isAdmin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).
  IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)

if (-not $isAdmin) {
  Write-Host "Solicitando permisos de Administrador para habilitar Firewall SOLO para tu VPN Tailscale (100.64.0.0/10)..." -ForegroundColor Yellow
  Start-Process powershell.exe -Verb RunAs -ArgumentList @(
    '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', "`"$PSCommandPath`""
  )
  exit 0
}

$root = Split-Path -Parent $PSScriptRoot
$serverExe = Join-Path $root 'server\bin\veredacam-server.exe'
$mtxExe = Join-Path $root 'deploy\bin\mediamtx.exe'

Get-NetFirewallRule -DisplayName 'Veredacam Tailscale*' -ErrorAction SilentlyContinue | Remove-NetFirewallRule

# Allow ONLY Tailscale CGNAT range (100.64.0.0/10) -> encrypted WireGuard peers on your own account
New-NetFirewallRule `
  -DisplayName 'Veredacam Tailscale Server HTTP/WS' `
  -Direction Inbound `
  -Action Allow `
  -Protocol TCP `
  -LocalPort 8080 `
  -Program $serverExe `
  -RemoteAddress '100.64.0.0/10' | Out-Null

New-NetFirewallRule `
  -DisplayName 'Veredacam Tailscale WebRTC Media' `
  -Direction Inbound `
  -Action Allow `
  -Protocol UDP `
  -LocalPort 8189 `
  -Program $mtxExe `
  -RemoteAddress '100.64.0.0/10' | Out-Null

$tsIp = ''
if (Get-Command tailscale -ErrorAction SilentlyContinue) {
  try { $tsIp = ((& tailscale ip -4) | Select-Object -First 1).Trim() } catch {}
}

Write-Host ""
Write-Host "Reglas de Firewall para Tailscale aplicadas:" -ForegroundColor Green
Write-Host "  - TCP 8080 (visor/API):  SOLO rango VPN Tailscale (100.64.0.0/10)"
Write-Host "  - UDP 8189 (WebRTC ICE): SOLO rango VPN Tailscale (100.64.0.0/10)"
Write-Host "  - Router de tu casa:     0 puertos abiertos a internet"
if ($tsIp) {
  Write-Host ""
  Write-Host "Tu URL remota desde 4G / otro Wi-Fi (con Tailscale activo en tu celular):" -ForegroundColor Cyan
  Write-Host "  http://$tsIp`:8080"
}
Write-Host ""
Read-Host "Presiona Enter para cerrar"
