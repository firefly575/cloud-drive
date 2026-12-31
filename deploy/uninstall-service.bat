@echo off
chcp 65001 >nul
setlocal

net session >nul 2>&1
if errorlevel 1 (
  echo Requesting administrator privileges to remove FireflyNetdisk service...
  powershell -NoProfile -Command "Start-Process -FilePath '%~f0' -Verb RunAs"
  exit /b
)

echo Stopping FireflyNetdisk service...
sc stop FireflyNetdisk >nul 2>&1
echo Removing FireflyNetdisk service...
sc delete FireflyNetdisk
echo Done.
pause
