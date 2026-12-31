# Firefly 服务端安装器（firefly-server-setup.exe）

开箱即用的 Windows 服务端安装器：内置预编译的服务端、管理器与图形化控制台，下载后无需再编译或手动编辑 `config.json`。

双击运行后：

1. 把内嵌的预编译程序释放到 `%LOCALAPPDATA%\FireflyServer\`：
   - `firefly.exe`（服务端，含内嵌 Web UI）
   - `firefly-manager.exe`（服务器管理器）
   - `firefly-console.exe`（图形化控制台）
2. 尝试从 GitHub 仓库 <https://github.com/firefly575/cloud-drive>（main 分支）下载服务端源代码压缩包，解压到
   `%LOCALAPPDATA%\FireflyServer\source`；**下载失败不影响使用**，仅无法查看源码；
3. 在桌面创建快捷方式「Firefly 服务器控制台.lnk」；
4. 生成 `%LOCALAPPDATA%\FireflyServer\使用说明.txt`。

## 使用

- 双击桌面「Firefly 服务器控制台」→ 点击「▶ 启动服务端」即可。
- 首次打开控制台会在其所在目录自动生成默认 `config.json`：
  - 普通文件：`C:\Users\<用户名>\FireflyServer\files`
  - 加密文件：`C:\Users\<用户名>\FireflyServer\encrypted`
  - 回收站：`C:\Users\<用户名>\FireflyServer\trash`
  - 数据目录（数据库/日志/缓存）：`C:\Users\<用户名>\FireflyServer\data`
- 控制台「用户文件储存路径」可分别修改普通文件、加密文件、回收站三个储存路径，保存后自动重启服务端生效；清空输入框保存恢复默认路径。

## 构建

安装器用 `//go:embed` 内嵌三个 exe，构建前需要先把编译好的 `firefly.exe`、`firefly-manager.exe`、`firefly-console.exe` 放到 `assets/` 下（其中 `firefly.exe` 需已内嵌构建后的前端）：

```powershell
# 1. 构建服务端、管理器、控制台（在 server 目录）
go build -trimpath -ldflags "-s -w" -o ..\dist\firefly.exe .\cmd\firefly
go build -trimpath -ldflags "-s -w" -o ..\dist\firefly-manager.exe .\cmd\firefly-manager
go build -trimpath -ldflags "-s -w" -o ..\dist\firefly-console.exe .\cmd\firefly-console

# 2. 复制到 installer/assets
mkdir assets -Force
copy ..\dist\firefly.exe assets\firefly.exe
copy ..\dist\firefly-manager.exe assets\firefly-manager.exe
copy ..\dist\firefly-console.exe assets\firefly-console.exe

# 3. 构建安装器（在 installer 目录）
go build -trimpath -ldflags "-s -w -H=windowsgui" -o ..\dist\firefly-server-setup.exe .
```

`assets/*.exe` 是构建产物，不提交到仓库。
