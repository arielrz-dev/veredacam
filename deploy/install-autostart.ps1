# Register Veredacam to start automatically at user logon (non-elevated) and create Desktop shortcut.
$ErrorActionPreference = 'Stop'
$startScript = Join-Path $PSScriptRoot 'start-veredacam.ps1'

# 1. Desktop shortcut (1-click desktop app launcher)
$desktop = [Environment]::GetFolderPath('Desktop')
$lnkPath = Join-Path $desktop 'Veredacam.lnk'
$wsh = New-Object -ComObject WScript.Shell
$sc = $wsh.CreateShortcut($lnkPath)
$sc.TargetPath = 'powershell.exe'
$sc.Arguments = "-NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File `"$startScript`""
$sc.WorkingDirectory = Split-Path -Parent $PSScriptRoot
$sc.Description = 'Abrir monitor multicamara Veredacam'
$sc.IconLocation = '%SystemRoot%\System32\SHELL32.dll,238'
$sc.Save()

# 2. Scheduled Task at current user logon (runs with normal user permissions, never admin)
$action = New-ScheduledTaskAction -Execute 'powershell.exe' `
  -Argument "-NoProfile -ExecutionPolicy Bypass -WindowStyle Hidden -File `"$startScript`""
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable
Register-ScheduledTask -TaskName 'VeredacamMonitor' -Action $action -Trigger $trigger -Settings $settings -Force | Out-Null

Write-Host "Listo:" -ForegroundColor Green
Write-Host "  - Acceso directo creado en: $lnkPath"
Write-Host "  - Arranque automatico registrado: tarea 'VeredacamMonitor' (al iniciar sesion)"
