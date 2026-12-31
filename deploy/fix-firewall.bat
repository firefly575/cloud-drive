@echo off
chcp 65001 >nul
setlocal
net session >nul 2>&1
if errorlevel 1 (
  echo Requesting administrator privileges...
  powershell -NoProfile -Command "Start-Process -FilePath '%~f0' -Verb RunAs"
  exit /b
)

echo Removing inbound BLOCK rules for firefly.exe...
powershell -NoProfile -Command "Get-NetFirewallApplicationFilter -ErrorAction SilentlyContinue | Where-Object { $_.Program -like '*firefly.exe' } | Get-NetFirewallRule | Where-Object { $_.Direction -eq 'Inbound' -and $_.Action -eq 'Block' } | Remove-NetFirewallRule -ErrorAction SilentlyContinue"

echo Adding inbound ALLOW rule for TCP 8080-8081...
netsh advfirewall firewall delete rule name="Firefly Netdisk (TCP 8080-8081)" >nul 2>&1
netsh advfirewall firewall add rule name="Firefly Netdisk (TCP 8080-8081)" dir=in action=allow protocol=TCP localport=8080,8081 profile=any

echo Adding inbound ALLOW rule for UDP 8097 (LAN discovery)...
netsh advfirewall firewall delete rule name="Firefly Netdisk Discovery (UDP 8097)" >nul 2>&1
netsh advfirewall firewall add rule name="Firefly Netdisk Discovery (UDP 8097)" dir=in action=allow protocol=UDP localport=8097 profile=any

echo Done. Phones on Tailscale or the same LAN can now reach the server on port 8080.
pause
