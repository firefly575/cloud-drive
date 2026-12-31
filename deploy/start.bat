@echo off
chcp 65001 >nul
setlocal EnableExtensions

rem 项目根目录：默认取本脚本上一级目录（deploy\..）。
rem 如果把脚本复制到其他位置使用，请把下一行等号后的路径改成你的实际项目根目录。
set "ROOT=%~dp0.."
if not exist "%ROOT%\dist\firefly-manager.exe" set "ROOT=C:\path\to\firefly"

set "MGR=%ROOT%\dist\firefly-manager.exe"
set "CFG=%ROOT%\config.json"
set "LAUNCHER=%ROOT%\dist\firefly-launcher.exe"
set "PANEL=http://127.0.0.1:8090"

rem 用法：双击 = 打开网盘后台管理面板；带参数 user = 打开网盘用户端窗口
if /i "%~1"=="user" goto :user
if /i "%~1"=="app" goto :user

if not exist "%MGR%" (
  echo [错误] 找不到后台管理器：%MGR%
  pause
  exit /b 1
)

rem 后台管理器未运行时先在后台启动它
netstat -ano -p tcp | findstr /R /C:"LISTENING" | findstr /C:":8090 " >nul
if errorlevel 1 (
  echo 正在启动网盘后台管理器...
  powershell -NoProfile -WindowStyle Hidden -Command "Start-Process -FilePath '%MGR%' -ArgumentList '-config','%CFG%' -WorkingDirectory '%ROOT%' -WindowStyle Hidden"
  powershell -NoProfile -Command "for ($i = 0; $i -lt 50; $i++) { try { $c = New-Object Net.Sockets.TcpClient; $c.Connect('127.0.0.1', 8090); $c.Close(); exit 0 } catch { Start-Sleep -Milliseconds 200 } }; exit 1"
  if errorlevel 1 (
    echo [错误] 后台管理器启动失败，请检查 %ROOT%\data\logs\manager.log
    pause
    exit /b 1
  )
)

start "" "%PANEL%"
exit /b 0

:user
if not exist "%LAUNCHER%" (
  echo [错误] 找不到桌面启动器：%LAUNCHER%
  pause
  exit /b 1
)
start "" "%LAUNCHER%" -url "http://127.0.0.1:8080"
exit /b 0
