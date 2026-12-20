# Remove Veredacam automatic startup task (keeps files and recordings intact)
$ErrorActionPreference = 'SilentlyContinue'
Unregister-ScheduledTask -TaskName 'VeredacamMonitor' -Confirm:$false
Write-Host "Arranque automatico 'VeredacamMonitor' eliminado." -ForegroundColor Yellow
