@echo off
chcp 65001 >nul
setlocal
set "ROOT=%~dp0.."
for %%I in ("%ROOT%\dist\firefly.exe") do set "EXE=%%~fI"
for %%I in ("%ROOT%\config.json") do set "CFG=%%~fI"

net session >nul 2>&1
if errorlevel 1 (
  echo Requesting administrator privileges to install FireflyNetdisk service...
  powershell -NoProfile -Command "Start-Process -FilePath '%~f0' -Verb RunAs"
  exit /b
)

echo Stopping process-mode server if running...
taskkill /F /IM firefly.exe >nul 2>&1

echo Creating Windows service FireflyNetdisk (Automatic start)...
sc delete FireflyNetdisk >nul 2>&1
sc create FireflyNetdisk binPath= "\"%EXE%\" -config \"%CFG%\"" start= auto DisplayName= "Firefly Netdisk"
if errorlevel 1 (
  echo [ERROR] Failed to create service.
  exit /b 1
)
sc description FireflyNetdisk "Firefly self-hosted netdisk (Go + SQLite WAL + WebDAV)"
sc start FireflyNetdisk
echo.
echo Service installed. Web UI: http://127.0.0.1:8080  Manager: http://127.0.0.1:8090
pause
