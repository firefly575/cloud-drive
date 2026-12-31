@echo off
chcp 65001 >nul
setlocal
echo Please enable the Windows "WebClient" service first (services.msc).
echo For plain HTTP Basic auth, Windows WebDAV may require BasicAuthLevel=2 under
echo HKLM\SYSTEM\CurrentControlSet\Services\WebClient\Parameters (administrator).
echo.
set /p USERNAME="Firefly username (default 1): "
if "%USERNAME%"=="" set "USERNAME=1"
set /p PASSWORD="Firefly token: "
net use Z: "http://127.0.0.1:8081" /user:"%USERNAME%" "%PASSWORD%"
if errorlevel 1 (
  echo Mount failed. Check WebDAV is enabled on port 8081 in the manager panel.
) else (
  echo Mounted Firefly WebDAV as Z:
)
pause
