@echo off
chcp 65001 >nul
setlocal
set "ROOT=%~dp0.."
for %%I in ("%ROOT%\dist\firefly.exe") do set "EXE=%%~fI"
set "NEW=%EXE%.new"

if not exist "%NEW%" (
  echo [ERROR] Update file not found: %NEW%
  pause
  exit /b 1
)

net session >nul 2>&1
if errorlevel 1 (
  echo Requesting administrator privileges...
  powershell -NoProfile -Command "Start-Process -FilePath '%~f0' -Verb RunAs"
  exit /b
)

echo Stopping FireflyNetdisk service...
sc stop FireflyNetdisk >nul 2>&1
timeout /t 3 /nobreak >nul
taskkill /F /IM firefly.exe >nul 2>&1

echo Replacing firefly.exe...
move /Y "%EXE%" "%EXE%.old" >nul
if errorlevel 1 (
  echo [ERROR] Cannot replace running firefly.exe. Please stop the service manually.
  pause
  exit /b 1
)
move /Y "%NEW%" "%EXE%" >nul

echo Starting FireflyNetdisk service...
sc start FireflyNetdisk
timeout /t 2 /nobreak >nul

echo Configuring firewall rule for TCP 8080-8081...
powershell -NoProfile -Command "Get-NetFirewallApplicationFilter -ErrorAction SilentlyContinue | Where-Object { $_.Program -like '*firefly.exe' } | Get-NetFirewallRule | Where-Object { $_.Direction -eq 'Inbound' -and $_.Action -eq 'Block' } | Remove-NetFirewallRule -ErrorAction SilentlyContinue" >nul 2>&1
netsh advfirewall firewall delete rule name="Firefly Netdisk (TCP 8080-8081)" >nul 2>&1
netsh advfirewall firewall add rule name="Firefly Netdisk (TCP 8080-8081)" dir=in action=allow protocol=TCP localport=8080,8081 profile=any >nul 2>&1

echo Configuring firewall rule for UDP 8097 (LAN discovery)...
netsh advfirewall firewall delete rule name="Firefly Netdisk Discovery (UDP 8097)" >nul 2>&1
netsh advfirewall firewall add rule name="Firefly Netdisk Discovery (UDP 8097)" dir=in action=allow protocol=UDP localport=8097 profile=any >nul 2>&1

del /F /Q "%EXE%.old" >nul 2>&1
echo Done. Open http://127.0.0.1:8080 and press Ctrl+F5 to refresh.
pause
