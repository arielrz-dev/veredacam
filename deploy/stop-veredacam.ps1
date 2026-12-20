# Stop all Veredacam background processes cleanly
$ErrorActionPreference = 'SilentlyContinue'

Get-Process -Name 'veredacam-server' | Stop-Process -Force
Get-Process -Name 'mediamtx' | Stop-Process -Force

Get-CimInstance Win32_Process -Filter "Name='python.exe'" |
  Where-Object { $_.CommandLine -like '*detector\main.py*' } |
  ForEach-Object { Stop-Process -Id $_.ProcessId -Force }

Write-Host "Veredacam detenido limpiamente." -ForegroundColor Yellow
