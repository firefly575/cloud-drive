# Firefly 网盘（cloud-drive）

Firefly 是一个自托管的私有网盘，包含 Go 服务端、Vue 3 Web 前端、服务器管理器、Windows 桌面客户端和 Android 客户端。

- 仓库：<https://github.com/firefly575/cloud-drive>
- 客户端与服务端安装器下载：[Releases](https://github.com/firefly575/cloud-drive/releases)
- 许可证：[AGPL-3.0](./LICENSE)

> [!WARNING]
> **直接克隆源码不能开箱即用，使用 Releases 安装包可以开箱即用。**
>
> - **想直接用**：下载 Releases 中的 `firefly-server-setup.exe`，双击安装后启动桌面「Firefly 服务器控制台」并点击「▶ 启动服务端」即可。安装器已内置编译好的 `firefly.exe`、`firefly-manager.exe`、`firefly-console.exe`，首次启动会自动生成默认 `config.json`，普通文件 / 加密文件 / 回收站的默认储存路径都在 C 盘当前用户文件夹下（`C:\Users\<用户名>\FireflyServer\files`、`encrypted`、`trash`，数据目录 `...\data`），无需构建或手动改配置。
> - **从源码运行或自行构建**：仓库里所有与作者本地环境相关的信息都已移除或替换为占位符，包括但不限于：存储路径、数据目录、服务端地址、局域网 IP、Tailscale IP、邮箱、SMTP 授权码、Android 签名密钥及其密码。按本文档「[必须替换的占位符](#必须替换的占位符)」补齐邮箱/客户端地址等配置后重新构建前端、服务端和客户端；只改其中一部分会出现页面为空、客户端连不上或无法注册/找回密码等问题。
> - Releases 中的 Windows 客户端、Android 客户端和**服务端安装器**同样由脱敏后的源码构建，不包含任何真实 IP、本地路径、邮箱或密钥。

---

## 功能特性

- **文件管理**：多级文件夹、新建文件夹、新建空白文件（均可自定义名称）、上传、下载、重命名、移动、复制（文件与文件夹；移动/复制窗口内也可直接新建文件夹）、删除、回收站、搜索、类型筛选、批量操作。
- **分批加载**：文件列表默认每次只加载 100 项（`GET /api/files?...&limit=100&offset=0`，服务端返回 `total` / `has_more`），页面滚动到底部自动加载下一批，也可点击列表底部的「加载更多（已加载 x / y 项）」；进入文件很多的文件夹不再一次性渲染全部条目，避免卡死。
- **文件夹访问密码**：在「我的文件」中**右键或长按文件夹**，在弹出菜单选择「添加访问密码」（已设置的文件夹可「修改访问密码」/「移除访问密码」）。与「隐藏」不同：仅对文件夹生效，设置后文件夹仍留在原列表、服务端存储位置不变；只是进入该文件夹（包括在服务端浏览器直接打开 Web 页面）时需要先输入密码。文件夹内的文件本身不加密，访问速度不受影响。密码以 bcrypt 哈希保存在 SQLite 中，解锁状态只保存在服务端内存，12 小时内有效，重启服务端后需要重新输入。
- **浏览体验**：向下滚动时工具栏吸顶常驻；页面离开顶部后右上角出现圆形半透明「回到顶部」按钮；在文件 / 加密文件 / 回收站分栏之间切换时，会保留各自上次浏览的文件夹与滚动位置。
- **分块上传与并发传输**：大文件分块与断点续传、SHA-256 秒传（相同内容去重）、多任务上传队列，关闭浮窗后可在「文件传输」查看进度。多个文件可以同时上传/下载：在「设置 → 传输设置」中可分别修改「同时上传文件数」与「同时下载文件数」（1–8，默认 2，仅保存在当前设备）；单个大文件内部仍按 4 并发上传分块。
- **传输记录**：支持暂停、继续、重试，以及仅删除本地传输记录而不删除网盘/磁盘文件。
- **加密空间**：独立加密文件区，按用户密码派生密钥并以 AES-256-GCM 分块加密（`FFLYENC1`），默认 30 分钟滑动解锁会话；加密文件不会暴露给 WebDAV、回收站或普通文件列表。
- **在线预览**：图片、视频缩放/平移，音频、PDF、Word 文档等常见类型预览；视频 HLS 转码与缩略图依赖 FFmpeg（可选）。
- **分享链接**：可设置有效期与访问密码，支持在线预览和下载。
- **WebDAV**：独立端口，使用网盘用户名 + 登录密码（Basic Auth），仅暴露普通文件。
- **公网地址（填一次，保存在本机）**：在「设置 → 公网地址」或客户端连接页/托盘「设置（服务器地址 / 公网地址）」中填入一次公网地址（如 `https://pan.example.com` 或 `http://203.0.113.5:8080`），即保存到当前设备（浏览器 `localStorage` + 桌面客户端 `public_url.txt` / Android `SharedPreferences`），之后无需重复填写；分享链接、连接方式列表会优先使用它。服务端在管理器面板「公网访问」、图形化控制台或 `config.json` 的 `manager.public_url` 保存后，网盘设置页会通过 `/api/config` 自动读取并预填（只预填，不会自动覆盖用户已保存的值）。
- **离线设置页**：没有连接服务器或尚未登录时，设置页（`/settings`、`/settings/cache`）仍然可以打开，可查看/修改公网地址、传输并发设置、清理本地缓存；账号与服务端信息会在连接恢复后自动加载。桌面端托盘菜单同样可以在不连接服务器时打开内置本地设置页。
- **服务端图形化控制台**：Windows 原生窗口程序 `firefly-console.exe`，可查看服务状态/版本/运行时长/公网地址/WebDAV 状态与三类储存目录，一键启动、停止、重启服务端，打开网盘和管理器面板，修改并保存公网地址、用户文件储存路径、WebDAV 启用状态与监听地址（保存后自动重启服务端生效）。
- **用户文件储存路径（普通文件 / 加密文件 / 回收站分别可设）**：服务端支持 `storage_root`（普通文件）、`vault_root`（加密空间/隐藏文件）、`trash_root`（回收站/litter）三个独立储存目录，图形化控制台提供三个输入框分别填写并保存；默认都在 C 盘当前用户文件夹（`C:\Users\<用户名>\FireflyServer\files`、`encrypted`、`trash`），留空保存恢复默认。旧版只写了 `storage_root` 的 `config.json` 自动兼容原有 `<storage_root>/encryption`、`<storage_root>/litter` 目录结构，不改动已有文件。
- **服务端一键安装器（开箱即用）**：`firefly-server-setup.exe` 内置预编译的服务端 `firefly.exe`（含内嵌 Web UI）、`firefly-manager.exe` 和图形化控制台 `firefly-console.exe`，双击安装到 `%LOCALAPPDATA%\FireflyServer` 并在桌面创建「Firefly 服务器控制台」快捷方式；首次启动控制台自动生成默认 `config.json`（C 盘用户文件夹储存路径）即可直接使用。同时会尽力从 GitHub（本仓库 `main` 分支）下载服务端源代码到 `source\` 供参考/自行构建，下载失败也不影响使用。
- **多用户与邮箱**：注册、登录、修改密码、通过邮箱验证码找回密码和绑定/换绑邮箱。
- **本地磁盘扫描导入**：把服务器本地目录导入到网盘账号，并支持目录/文件对账（reconcile）和隐藏/解除隐藏。**重复导入修复**：通过 `files.is_ref` 引用标记与内容指纹去重，重复扫描同一目录时会跳过已导入的文件（返回 `imported_files` / `imported_dirs` / `skipped` 统计，提示「跳过 N 个内容重复的文件」），不会在网盘里再次生成重复条目，也不会删除或移动磁盘上的原文件。
- **服务器管理器**：本地管理面板（默认 `127.0.0.1:8090`），启停/重启服务端、查看运行状态、磁盘/内存指标和日志、修改公网地址等配置、检测 Tailscale 状态。
- **连接服务器（不强制依赖 Tailscale）**：
  - 服务端内置 UDP 局域网发现（默认端口 8097），同一 Wi-Fi 下的客户端可一键搜索并连接。
  - 支持手动填写外网 IP / 域名 / 内网 IP（自动补全 `http://` 与 `:8080`），不再局限于固定预设。
  - Tailscale 仅作为可选的远程访问方式保留；上次保存的地址、`launcher.json` 预设仍按优先级生效。
  - 桌面与 Android 客户端在地址不可达时显示内置「连接服务器」页面，可搜索或手填地址，并可同时填写要保存在本机的公网地址；也可在网盘「设置 → 更换连接方式」中随时切换。
- **多端访问**：
  - Web 前端（桌面浏览器 / 手机浏览器）
  - Windows 桌面客户端（原生 WebView2 窗口，非浏览器套壳）
  - Android 客户端（增强 WebView，支持系统下载、分享、返回键导航、局域网搜索、自定义服务器地址与公网地址本地保存）

---

## 快速上手（使用 Releases 安装包，开箱即用）

1. **安装服务端**：从 [Releases](https://github.com/firefly575/cloud-drive/releases) 下载并双击 `firefly-server-setup.exe`。安装器会把内置的 `firefly.exe`、`firefly-manager.exe`、`firefly-console.exe` 释放到 `%LOCALAPPDATA%\FireflyServer\`，在桌面创建「Firefly 服务器控制台」快捷方式，并尝试下载服务端源代码到 `%LOCALAPPDATA%\FireflyServer\source\`（下载失败不影响使用）。
2. **启动服务端**：双击桌面「Firefly 服务器控制台」→ 点击「▶ 启动服务端」即可，无需编译或手动编辑配置。首次打开控制台会在其所在目录自动生成默认 `config.json`：
   - 普通文件：`C:\Users\<用户名>\FireflyServer\files`
   - 加密文件：`C:\Users\<用户名>\FireflyServer\encrypted`
   - 回收站：`C:\Users\<用户名>\FireflyServer\trash`
   - 数据目录（数据库/日志/缓存）：`C:\Users\<用户名>\FireflyServer\data`
3. **修改储存路径（可选）**：在控制台「用户文件储存路径」中分别填写「普通文件 / 加密文件 / 回收站」三个文件夹路径，点击「保存储存路径」，控制台会写入 `config.json` 并自动重启服务端生效；清空输入框后保存恢复默认路径。修改路径不会自动迁移已有文件，如需保留旧文件请先手动移动到新目录。
4. **其他设置（可选）**：在控制台填写「公网地址」并保存，或启用/修改 WebDAV 配置并保存，保存后自动重启服务端生效。
5. **连接客户端**：
   - 浏览器访问 `http://<服务器IP>:8080`；
   - Windows 运行 `firefly-launcher-windows-x64.exe`，首次打开按提示搜索局域网服务器或填写地址，并可顺便填写公网地址保存到本机；
   - Android 安装 `firefly-launcher-android.apk`，首屏搜索局域网服务器或填写地址，同样可在「公网地址（可选，保存在本机）」中填一次即可。
6. **登录**：默认账号 `1 / 1`，登录后请立即在「设置」中修改密码。
7. **从源码定制（可选）**：安装器下载的源码位于 `%LOCALAPPDATA%\FireflyServer\source\`（或自行 `git clone`），按「[配置服务端](#配置服务端)」与「[构建与运行](#构建与运行)」修改并重新构建即可。

---

---

## 仓库结构

```text
cloud-drive/
├─ server/                         Go 服务端（API + 内嵌 Web UI + WebDAV + 管理器）
│  ├─ cmd/firefly/                 主服务端入口
│  ├─ cmd/firefly-manager/         服务器管理器入口
│  ├─ cmd/firefly-console/         Windows 图形化服务器控制台（原生 Win32 窗口）
│  └─ internal/
│     ├─ config/                   配置结构与默认值（默认 C 盘用户文件夹）
│     ├─ server/                   文件、上传、分享、加密空间、文件夹访问密码(access.go)、WebDAV、媒体、认证等
│     ├─ manager/                  管理器后端与内嵌管理页面
│     ├─ metrics/                  Prometheus 指标
│     ├─ store/                    SQLite 存储与迁移
│     ├─ service/                  Windows 服务封装
│     └─ webui/                    内嵌前端产物目录（初始只有 .gitkeep，构建后生成）
├─ web/                            Vue 3 + Vite 前端
│  ├─ src/
│  │  └─ publicUrl.js              公网地址本地保存/读取工具
│  └─ scripts/copy-dist.mjs        构建后复制到 server/internal/webui/dist
├─ launcher/
│  ├─ desktop/                     Windows 桌面启动器（Go + WebView2）
│  └─ android/                     Android 启动器（Java + WebView）
├─ installer/                      服务端一键安装器（Go，内置服务端/管理器/控制台，开箱即用）
├─ deploy/                         Windows 服务与运维脚本（.bat）
├─ scripts/e2e.py                  端到端验收脚本（仅用于测试实例）
├─ config.example.json             服务端配置模板（复制为 config.json 后修改）
├─ launcher.example.json           桌面客户端配置模板（复制为 launcher.json 后修改）
├─ .gitignore / .gitattributes
├─ LICENSE                         AGPL-3.0
└─ README.md
```

以下内容**不在仓库中**，需要你自己准备或构建生成：

- `config.json`、`launcher.json`、`launcher/desktop/launcher.json`（本地配置，已被 `.gitignore` 忽略）
- `data/`（SQLite 数据库、日志、缩略图、HLS 缓存、上传临时文件）
- `dist/`（服务端/管理器/客户端二进制）
- `web/node_modules/`、`web/dist/`、`server/internal/webui/dist/` 里的构建产物
- `installer/assets/firefly-console.exe`（构建安装器前由控制台构建产物复制而来）
- `tools/ffmpeg.exe`（可选，需自行下载或安装）
- Android 签名密钥（`*.jks`、`*.keystore`）及密码
- 任何证书、私钥、`.env` 文件

---

## 必须替换的占位符

带 `<...>` 的名称是占位符，必须换成你自己的真实值。**Releases 安装器已改为开箱即用**：储存路径默认在 C 盘用户文件夹，不再需要 `<STORAGE_ROOT>` / `<DATA_DIR>`；直接从源码构建或在源码上启用邮箱验证码时仍需处理以下占位符。

| 占位符 | 出现位置 | 替换为 |
|---|---|---|
| `<SMTP_HOST>` | `server/internal/config/config.go` 默认值（`config.example.json` 的 SMTP 字段留空） | 你的 SMTP 服务器地址，例如 `smtp.example.com` |
| `<SMTP_USERNAME>` | 同上 | 发件邮箱账号 |
| `<SMTP_PASSWORD_OR_AUTH_CODE>` | 同上 | 邮箱密码或 SMTP 授权码（不是登录密码，按邮箱服务商说明获取） |
| `<SMTP_FROM>` | 同上 | 发件人邮箱地址，通常与 `<SMTP_USERNAME>` 相同 |
| `<TAILSCALE_IP>` | `web/src/views/Settings.vue`、`launcher/android/app/src/main/java/cn/firefly/launcher/MainActivity.java` | 服务端的 Tailscale IP（不带 `http://`） |
| `<LAN_IP>` | 同上 | 服务端在局域网内的 IP（不带 `http://`） |
| `<SERVER_IP>` | `launcher.example.json`（复制为 `launcher.json` 后） | 桌面客户端要连接的服务端 IP 或域名 |
| `C:\path\to\firefly` | `deploy/start.bat` 的备用路径 | 脚本不在 `deploy/` 目录时项目根目录的实际路径 |
| `<FIREFLY_DATA_DIR>`、`<FIREFLY_STORAGE_ROOT>`、`<FFMPEG_PATH>` | `scripts/e2e.py` 环境变量默认值 | 测试实例的 `data_dir`、`storage_root` 和 FFmpeg 实际路径；通过环境变量传入，不要直接依赖占位符默认值 |
| `<KEYSTORE_PATH>`、`<KEY_ALIAS>`、`<KEYSTORE_PASSWORD>`、`<KEY_PASSWORD>` | 仅出现在下方 Android 签名示例命令中 | 你自己生成的签名密钥路径、别名和密码 |

补充说明：

- `config.example.json` 中的 `storage_root`、`vault_root`、`trash_root`、`data_dir` 默认留空表示使用 C 盘用户文件夹下的默认路径；也可以填写绝对路径。主程序 `server/internal/config/config.go` 在全新安装（没有 `config.json`）时会直接生成带默认绝对路径的配置并自动创建目录。
- `config.json` 里的 `listen`、`webdav.listen`、`manager.listen` 默认端口（8080 / 8081 / 8090）不是个人隐私，可按需保留或修改；如果部署在公网，请同时配置防火墙、HTTPS 反向代理和访问控制。
- `config.example.json` 中的 `manager.server_exe`、`ffmpeg_path`、`web_dir` 留空表示自动发现：管理器默认使用同目录的 `firefly.exe`；FFmpeg 会依次查找配置路径、`tools/ffmpeg.exe`、`ffmpeg.exe` 和 `PATH`；`web_dir` 留空时使用服务端内嵌前端。
- 运行时生成的分享签名密钥、加密空间包装密钥、会话和密码哈希保存在 `data_dir/firefly.db` 中，**不要提交数据库**，并做好备份与访问控制。

---

## 环境要求

| 组件 | 要求 |
|---|---|
| 服务端 / 管理器 | Windows 10/11 x64（服务与管理器面向 Windows；核心 Go 代码可跨平台编译）；Go **1.23+**；SQLite 为纯 Go 驱动，无需 CGO |
| Web 前端 | Node.js **20+**、npm；Vue 3 + Vite 6 |
| FFmpeg（可选） | 用于视频缩略图和 HLS 转码；未配置时普通上传、下载、图片预览等不受影响 |
| Windows 桌面客户端 | Windows 10/11 x64、Microsoft Edge WebView2 Runtime；Go 1.23+ 构建 |
| Android 客户端 | JDK **17**、Android SDK（compileSdk/targetSdk **35**）、Android Gradle Plugin 8.13.0、Gradle **9.x**（本项目使用 9.5.0 验证） |
| 服务端图形化控制台 / 安装器 | Windows 10/11 x64；Go 1.23+ 构建；安装器下载源码需能访问 `github.com`；作为 Windows 服务启停时需管理员权限 |

---

## 配置服务端

### 1. 创建配置文件

在仓库根目录执行：

```powershell
Copy-Item config.example.json config.json
```

**使用 Releases 安装器时不需要手动创建 `config.json`**：首次启动控制台会自动生成包含默认值的 `config.json`（储存路径默认在 C 盘当前用户文件夹，开箱即用）。只有从源码运行或需要自定义时才手动编辑：`config.example.json` 中 `storage_root` / `vault_root` / `trash_root` / `data_dir` 留空即使用默认的 `C:\Users\<用户名>\FireflyServer\files`、`encrypted`、`trash`、`data`（Linux 下为 `$HOME/FireflyServer/...`）；如需邮箱验证码功能，把 `email.enabled` 设为 `true` 并填写真实的 SMTP 信息，不需要邮箱时保持 `false`。

字段说明：

| 字段 | 说明 |
|---|---|
| `listen` | API 与 Web UI 监听地址，默认 `0.0.0.0:8080` |
| `storage_root` | **普通文件**储存根目录（按用户分目录存放），默认 `C:\Users\<用户名>\FireflyServer\files`；可在图形化控制台「用户文件储存路径 → 普通文件」修改 |
| `vault_root` | **加密文件**（加密空间/隐藏文件）储存根目录，默认 `C:\Users\<用户名>\FireflyServer\encrypted`；控制台「加密文件」可修改。旧配置缺少该字段时自动沿用 `<storage_root>/encryption` |
| `trash_root` | **回收站**（litter）储存根目录，默认 `C:\Users\<用户名>\FireflyServer\trash`；控制台「回收站」可修改。旧配置缺少该字段时自动沿用 `<storage_root>/litter` |
| `data_dir` | 数据库、日志、上传分块、缩略图、HLS 缓存目录，默认 `C:\Users\<用户名>\FireflyServer\data`，必须可写 |
| `webdav.enabled` / `webdav.listen` | 是否启用 WebDAV 及其监听地址，默认 `0.0.0.0:8081` |
| `manager.listen` | 服务器管理器面板地址，默认仅本机 `127.0.0.1:8090` |
| `manager.server_exe` | 管理器启动的服务端程序路径；留空使用管理器同目录的 `firefly.exe` |
| `manager.public_url` | 对外访问 URL（公网 IP / 域名，可带路径前缀，如 `https://pan.example.com`）。客户端通过 `GET /api/config` 读取并用于设置页预填，分享链接优先使用；可在管理器面板「公网访问」、图形化控制台或 `config.json` 中修改，保存后重启服务端生效。留空表示未设置 |
| `discovery.enabled` | 是否开启 UDP 局域网发现，默认 `true`；设为 `false` 可关闭 |
| `discovery.port` | 局域网发现监听的 UDP 端口，默认 `8097` |
| `discovery.name` | 发现响应中返回的服务器名称；留空使用 `firefly` |
| `ffmpeg_path` | FFmpeg 可执行文件路径；留空自动查找 |
| `web_dir` | 外部前端构建目录（开发时方便改页面）；留空使用内嵌前端 |
| `email.enabled` | 是否启用邮箱验证码；关闭时注册/找回密码/换绑邮箱不可用，已登录用户仍可使用 |
| `email.smtp_host` / `email.smtp_port` | SMTP 主机和端口；465 使用隐式 TLS，其他端口在服务器支持时使用 STARTTLS |
| `email.username` / `email.password` | SMTP 登录账号和密码/授权码 |
| `email.from` / `email.from_name` | 发件人地址与显示名称 |

> 服务端启动时会调用 `EnsureDirs()` 自动创建 `storage_root`、`vault_root`、`trash_root`、`data_dir` 及子目录；空值或残留的 `<...>` 占位符会自动回退为 C 盘用户文件夹下的默认路径。**修改储存路径不会自动迁移已有文件**：如需保留旧数据，请先停止服务端，把旧目录内容手动复制/移动到新目录后再启动。

> [!NOTE]
> **升级兼容**：旧版配置只有 `storage_root`（例如 `A:/picturevideo`）时，新版会自动把加密文件解析到 `<storage_root>/encryption`、回收站解析到 `<storage_root>/litter`，与旧版目录结构完全一致，不会改变已有服务端的数据位置。

### 2. 首次启动后的默认账号

数据库为空时，服务端会自动创建一个初始账号：

- 用户名：`1`
- 密码：`1`

**首次登录后请立即在「设置」中修改密码。** 绝对不要把默认密码暴露到公网。需要新增用户时必须先配置好 SMTP 邮箱，因为注册需要邮箱验证码。

---

## 构建与运行

以下命令均假设从仓库根目录开始。服务端和前端需要先构建前端，把页面产物放进 `server/internal/webui/dist`；仓库中该目录初始只有 `.gitkeep`，所以不构建前端直接 `go build` 服务端虽然可能编译通过，但 Web 页面是空的。

### 1. 构建前端

```powershell
cd web
npm ci
npm run build
cd ..
```

构建产物生成在 `web/dist`，并由 `web/scripts/copy-dist.mjs` 自动复制到 `server/internal/webui/dist`。

### 2. 构建服务端与管理器

```powershell
New-Item -ItemType Directory -Force dist | Out-Null
cd server
go build -trimpath -o ../dist/firefly.exe ./cmd/firefly
go build -trimpath -o ../dist/firefly-manager.exe ./cmd/firefly-manager
cd ..
```

### 3. 启动服务端

先确保仓库根目录已有配置好的 `config.json`，然后：

```powershell
.\dist\firefly.exe -config .\config.json
```

- Web UI / API：`http://127.0.0.1:8080`
- WebDAV：`http://127.0.0.1:8081`（如已启用）
- 健康检查：`http://127.0.0.1:8080/healthz`

服务端也可以用 `FIREFLY_CONFIG` 环境变量指定配置文件；`-config` 参数优先。

### 4. 启动服务器管理器（可选）

```powershell
.\dist\firefly-manager.exe -config .\config.json
```

浏览器打开 `http://127.0.0.1:8090`。管理器提供 `-config` 参数；`server_exe` 留空时它会使用同目录的 `firefly.exe`。如果服务端已经作为 Windows 服务运行，管理器会识别服务状态并交由服务管理启停。

### 5. 构建服务端图形化控制台（Windows）

```powershell
cd server
go build -trimpath -ldflags "-s -w" -o ..\dist\firefly-console.exe .\cmd\firefly-console
cd ..
```

控制台是原生 Win32 窗口程序，无第三方 GUI 依赖；`-config <路径>` 可显式指定 `config.json`。

### 6. 构建服务端一键安装器

安装器通过 `//go:embed` 内嵌 **三个** exe：服务端 `firefly.exe`、管理器 `firefly-manager.exe`、图形化控制台 `firefly-console.exe`。请先完成「2. 构建服务端与管理器」和「5. 构建服务端图形化控制台」，再把它们复制到 `installer\assets\`：

```powershell
New-Item -ItemType Directory -Force installer\assets | Out-Null
Copy-Item dist\firefly-console.exe installer\assets\firefly-console.exe -Force
Copy-Item dist\firefly.exe installer\assets\firefly.exe -Force
Copy-Item dist\firefly-manager.exe installer\assets\firefly-manager.exe -Force
cd installer
go build -trimpath -ldflags "-s -w -H=windowsgui" -o ..\dist\firefly-server-setup.exe .
cd ..
```

> 内嵌的 `firefly.exe` 必须已经包含构建后的前端（即 `server/internal/webui/dist` 中有 `npm run build` 的产物），否则用户打开网盘页面会空白。

更多说明见 [`installer/README.md`](./installer/README.md)。

### 7. 部署为 Windows 服务（可选）

`deploy/` 下的脚本需要管理员权限，并假定 `dist\firefly.exe`、`dist\firefly-manager.exe`、根目录 `config.json` 已就绪：

| 脚本 | 作用 |
|---|---|
| `deploy\install-service.bat` | 注册 `FireflyNetdisk` 自动启动服务并启动 |
| `deploy\update-webui.bat` | 把 `dist\firefly.exe.new` 替换为 `dist\firefly.exe`，重启服务并放行防火墙 TCP 8080/8081 与 UDP 8097 |
| `deploy\fix-firewall.bat` | 删除阻止规则并添加 TCP 8080,8081 与 UDP 8097 入站放行规则 |
| `deploy\start.bat` | 双击启动后台管理器并打开 `http://127.0.0.1:8090`；`start.bat user` 打开桌面客户端 |
| `deploy\mount-webdav.bat` | 将本机 WebDAV 映射为 `Z:` 盘（需先启用 Windows WebClient） |
| `deploy\uninstall-service.bat` | 停止并删除 `FireflyNetdisk` 服务 |

使用前请检查脚本内路径和服务账号权限；`deploy\start.bat` 中的 `C:\path\to\firefly` 是备用根目录占位符。

---

## 服务端图形化控制台与一键安装器

### 一键安装器（firefly-server-setup.exe，开箱即用）

安装器位于 Releases，也可按「[构建服务端一键安装器](#6-构建服务端一键安装器)」自行构建。双击运行后会自动完成：

1. 把内嵌的预编译程序释放到 `%LOCALAPPDATA%\FireflyServer\`：`firefly.exe`（服务端，含内嵌 Web UI）、`firefly-manager.exe`（服务器管理器）、`firefly-console.exe`（图形化控制台）；
2. 尽力从 `https://github.com/firefly575/cloud-drive/archive/refs/heads/main.zip` 下载 `main` 分支源代码压缩包并解压到 `%LOCALAPPDATA%\FireflyServer\source`（仅作源码参考/自行构建用；**下载失败不影响安装和使用**，界面会注明）；
3. 在桌面创建「Firefly 服务器控制台」快捷方式（指向 `firefly-console.exe`）；
4. 生成 `%LOCALAPPDATA%\FireflyServer\使用说明.txt`，界面显示安装进度，完成后可直接点击「启动控制台」，需要时也可点击「重新安装」。

> [!NOTE]
> - **无需再编译或手动编辑配置**：安装完成后双击桌面「Firefly 服务器控制台」→「▶ 启动服务端」即可。首次打开控制台会在其所在目录自动生成默认 `config.json`，普通文件 / 加密文件 / 回收站的储存路径都在 C 盘用户文件夹（`C:\Users\<用户名>\FireflyServer\files`、`encrypted`、`trash`，数据目录 `...\data`）。
> - 如果写入内置程序失败（例如旧的控制台/服务端仍在运行占用文件），请先关闭它们再点击「重新安装」。
> - 若网络无法访问 GitHub 只是无法下载源码，不影响已安装的服务端/控制台运行；需要源码时可按「[构建与运行](#构建与运行)」手动克隆构建。

### 图形化控制台（firefly-console.exe）

启动方式：双击桌面「Firefly 服务器控制台」，或直接运行 `%LOCALAPPDATA%\FireflyServer\firefly-console.exe`（可加 `-config <config.json 路径>` 指定配置）。

窗口内容与操作：

| 区域 | 功能 |
|---|---|
| 服务状态 | 实时显示服务状态（Windows 服务 `FireflyNetdisk` 运行中/已停止，或未安装服务时的进程模式）、服务地址、健康检查结果、服务版本与运行时长、公网地址、WebDAV 状态、当前配置文件路径、普通文件 / 加密文件 / 回收站储存目录、数据目录 |
| 顶部按钮 | 「▶ 启动服务端」「■ 停止服务端」「⟳ 重启服务端」；「打开网盘」在浏览器打开 `http://127.0.0.1:<listen 端口>`；「打开管理器面板」打开 `http://127.0.0.1:<manager 端口>`（默认 8090） |
| 公网地址 | 输入框 + 「保存公网地址」：写入 `config.json` 的 `manager.public_url`（留空表示清除），保存后自动重启服务端使其生效；网盘客户端的「设置 → 公网地址」会读取该值，分享链接优先使用它 |
| 用户文件储存路径 | 「普通文件」「加密文件」「回收站」三个输入框 + 「保存储存路径」：分别写入 `config.json` 的 `storage_root` / `vault_root` / `trash_root`，自动创建目录并重启服务端生效。默认值为 `C:\Users\<用户名>\FireflyServer\files` / `encrypted` / `trash`；清空输入框后保存恢复默认；三个路径不能相同；不支持直接填磁盘根目录（需指定文件夹）。修改路径不会自动迁移旧文件，需手动移动 |
| WebDAV 配置 | 「启用 WebDAV 服务」勾选框 + 监听地址（默认 `0.0.0.0:8081`）+ 「保存 WebDAV 配置」：写入 `config.json` 的 `webdav.enabled` / `webdav.listen`，保存后自动重启服务端生效 |

> [!IMPORTANT]
> - **配置文件查找顺序**：`-config` 参数 > 控制台 exe 所在目录 > 其上级 1~3 级目录 > `%LOCALAPPDATA%\FireflyServer` 及其 `source` 子目录；优先选用包含完整服务端设置（`web_dir` / `ffmpeg_path` / `manager.server_exe` 非空）的 `config.json`。找不到配置时会在控制台 exe 所在目录自动生成默认 `config.json`（开箱即用）。
> - **管理员权限**：若已安装 Windows 服务 `FireflyNetdisk`，启动/停止/重启服务端需要管理员权限，控制台会自动弹出 UAC 确认（请在弹窗点「是」）；未安装服务时以子进程方式运行服务端，程序路径取 `manager.server_exe`，留空则查找配置目录及上级目录中的 `firefly.exe`，找不到时提示「找不到服务端程序 firefly.exe」。
> - 修改 `config.json` 需要有该文件所在目录的写权限（例如服务端部署在 `D:\FireflyServer` 这类普通目录；如果配置文件受保护，请以管理员身份运行控制台）。

---

## Windows 桌面客户端

桌面客户端是 Go + WebView2 的原生窗口程序，源码在 `launcher/desktop/`。它按以下顺序寻找配置文件（`launcher.json` 与 `config.json` 独立查找）：

1. 可执行文件所在目录
2. 可执行文件所在目录的上一级、上两级、上三级目录
3. 环境变量 `FIREFLY_HOME` 指定的目录及其 `dist` 子目录

`launcher.json` 字段：

```json
{
  "url": "http://<SERVER_IP>:8080",
  "manager_url": "http://127.0.0.1:8090",
  "profile": "",
  "public_url": ""
}
```

- `url`：要打开的网盘地址；未配置时根据 `config.json` 的 `listen` 回退到 `http://127.0.0.1:<port>`。
- `manager_url`：托盘菜单「打开服务器管理器」使用的地址；未配置时回退到 `http://127.0.0.1:<manager port>`。
- `profile`：WebView2 用户数据目录；留空使用默认位置。
- `public_url`：可选的公网地址初始值；用户在客户端中填写并保存后，会写入客户端配置目录下的 `public_url.txt` 并优先使用，无需重复填写。
- 如果没有 `launcher.json`，本地运行时使用 `http://127.0.0.1:8080`。

公网地址与本地设置页：

- 客户端把公网地址保存在本地文件 `public_url.txt`（位于客户端状态/配置目录，与 `profile` 同级的默认配置目录），网盘网页「设置 → 公网地址」通过注入的 `window.FireflyNative.getPublicUrl()/setPublicUrl()` 与它双向同步；即使不连接服务器也可以修改并保存。
- 托盘菜单新增「**设置（服务器地址 / 公网地址）**」，会直接打开内置的本地设置页（不依赖服务端是否在线）：可填写/切换服务器地址（含「搜索局域网服务器」）并填写公网地址，保存后立即生效。
- 连接服务器的内置页面也包含「公网地址（可选，保存在本机）」输入框，与服务器地址一起保存到本机。

连接逻辑（不依赖 Tailscale）：

1. 服务器地址优先级：命令行 `-url` > 已保存的服务器地址（在连接页或网盘设置中切换后写入客户端配置目录）> `launcher.json` 的 `url` > 本地回环地址。
2. 启动时如果当前地址不可达，会自动显示内置的「连接服务器」页面：
   - 「搜索局域网服务器」通过 UDP 8097 广播发现同一网络内的 Firefly 服务端（无需 Tailscale）；
   - 也可以填写外网 IP、域名或内网 IP（不填端口默认 8080），保存前会先探测连通性，成功后记住该地址。
3. 已连接后，在网盘「设置 → 更换连接方式」中同样可以搜索局域网或填写任意地址。
4. 局域网搜索需要在服务端防火墙放行 UDP 8097（`deploy\fix-firewall.bat` 已包含），且设备与服务器处于同一网段、路由器未开启 AP 隔离。

配置方法：

```powershell
Copy-Item launcher.example.json dist\launcher.json
# 编辑 dist\launcher.json，把 <SERVER_IP> 换成你的服务端 IP 或域名
```

构建：

```powershell
cd launcher\desktop
go build -trimpath -ldflags "-s -w" -o ..\..\dist\firefly-launcher.exe .
cd ..\..
```

仓库已经为 Windows amd64 附带应用图标资源（`rsrc_windows_amd64.syso`，由 `icon.ico` 生成）；如需替换图标，用 `rsrc` 等工具重新生成该文件即可。客户端运行依赖系统已安装 Microsoft Edge WebView2 Runtime。命令行参数：`-url`、`-manager`、`-keep-cache`、`-profile`、`-devtools`。

---

## Android 客户端

Android 客户端源码在 `launcher/android/`，包名 `cn.firefly.launcher`，界面名称为 `firefly网盘`。

### 1. 修改服务端地址

客户端首屏与设置页都支持「搜索局域网服务器」（UDP 8097 广播）和「自定义地址（外网 IP / 域名 / 内网 IP）」，**不安装 Tailscale 也能连接**。下面的两个常量只是可选的快捷预设：

```java
private static final String URL_TAILSCALE = "http://<TAILSCALE_IP>:8080";
private static final String URL_LAN = "http://<LAN_IP>:8080";
```

如需保留快捷预设，把 `<TAILSCALE_IP>` 和 `<LAN_IP>` 替换成你的真实 IP（例如 Tailscale 分配的 `100.x.y.z` 和局域网地址 `192.168.x.x`）；不替换也可以直接使用搜索或手填地址。Web 端的连接预设位于 `web/src/views/Settings.vue` 的 `DEFAULT_SERVER_OPTIONS`，同样需要替换并重新执行 `npm run build` 才能显示你的快捷预设。

局域网发现需要 `ACCESS_WIFI_STATE` 与 `CHANGE_WIFI_MULTICAST_STATE` 权限（已写入 `AndroidManifest.xml`），搜索时请保持 Wi-Fi 开启且与服务端处于同一网段。当前版本 `versionName 2.2.0` / `versionCode 4`。

公网地址与离线设置：

- 首屏（未连接服务器时显示的内置设置页）在「连接并进入网盘」按钮下方新增「**公网地址（可选，保存在本机）**」输入框与「保存公网地址」按钮：填写一次即保存在本机 `SharedPreferences`（`firefly` / `public_url`），之后不需要重复填写，留空保存即清除。
- 网页端「设置 → 公网地址」通过 `window.FireflyNative.getPublicUrl()/setPublicUrl()` 读写同一份本地值；未连接服务器时该内置页面依然可打开并修改公网地址。
- 格式校验与网页端一致：可省略 `http://`，未写端口时 `http://` 默认补 `:8080`，`https://` 默认 443；保存后显示规范化后的地址。

### 2. 构建 Release APK

先确认环境变量或命令行参数指向 JDK 17 和 Android SDK 35：

```powershell
cd launcher\android
gradle --no-daemon assembleRelease
```

未配置签名时产物为未签名 APK：`app\build\outputs\apk\release\app-release-unsigned.apk`。

### 3. 使用自己的密钥签名

仓库**不包含**签名密钥。请生成并妥善保管自己的 keystore（不要提交到 Git，不要泄露密码）：

```powershell
keytool -genkeypair -v `
  -keystore "<KEYSTORE_PATH>" -alias "<KEY_ALIAS>" `
  -keyalg RSA -keysize 2048 -validity 10000
```

`zipalign` 与 `apksigner` 位于 Android SDK 的 `build-tools\<版本>\` 目录：

```powershell
$BT = "<ANDROID_SDK>\build-tools\<BUILD_TOOLS_VERSION>"
& "$BT\zipalign.exe" -f -p 4 `
  app\build\outputs\apk\release\app-release-unsigned.apk app-release-aligned.apk
& "$BT\apksigner.bat" sign `
  --ks "<KEYSTORE_PATH>" --ks-key-alias "<KEY_ALIAS>" `
  --ks-pass "pass:<KEYSTORE_PASSWORD>" --key-pass "pass:<KEY_PASSWORD>" `
  --out firefly-launcher-android.apk app-release-aligned.apk
& "$BT\apksigner.bat" verify firefly-launcher-android.apk
```

> 更新已安装的客户端必须使用同一签名密钥，否则 Android 会拒绝覆盖安装。正式签名建议通过环境变量或本地未入库的 `keystore.properties` 注入，不要把真实密码写进 `build.gradle`。
>
> **签名变更提示**：Releases 中的 v2.2.0 APK 使用与旧版 v2.0.0（一次性密钥）不同的签名密钥。如果手机上已安装过旧版，请先卸载旧版再安装 v2.2.0（卸载不会影响网盘内的数据）。

Android 客户端使用 HTTP 明文加载 Web UI（方便局域网/Tailscale 直连）；如果服务端暴露在公网，请自行在反向代理上启用 HTTPS，并重新评估网络安全配置。

---

## 端到端测试脚本

`scripts/e2e.py` 只依赖 Python 标准库，通过 HTTP API 验证注册、登录、上传/秒传/断点续传、回收站、分享、加密空间、WebDAV 等流程。它会创建测试用户和文件、删除数据并直接读取 SQLite 数据库，因此**只能对专用的测试服务端实例运行，绝不能指向生产数据**。

先启动一个使用独立 `storage_root` / `data_dir` 的测试服务端，再设置环境变量：

```powershell
$env:FIREFLY_DATA = "<FIREFLY_DATA_DIR>"       # 测试服务端的 data_dir
$env:FIREFLY_STORAGE = "<FIREFLY_STORAGE_ROOT>" # 测试服务端的 storage_root
$env:FIREFLY_FFMPEG = "<FFMPEG_PATH>"           # 测试用 ffmpeg 路径
python scripts\e2e.py http://127.0.0.1:8080
```

不设置环境变量时，脚本中的默认值是占位符，无法直接使用。

---

## 客户端发布包（Releases）

Releases 提供 Windows 客户端、Android 客户端和**服务端一键安装器**：

| 文件 | 平台 | 说明 |
|---|---|---|
| `firefly-launcher-windows-x64.exe` | Windows 10/11 x64 | 桌面客户端，需 WebView2 Runtime |
| `firefly-launcher-android.apk` | Android 7.0+（minSdk 24） | Android 客户端（`versionName 2.2.0` / `versionCode 4`，已签名） |
| `firefly-server-setup.exe` | Windows 10/11 x64 | 服务端一键安装器（开箱即用）：内置 `firefly.exe`、`firefly-manager.exe`、图形化控制台 `firefly-console.exe`，释放到 `%LOCALAPPDATA%\FireflyServer\` 并创建桌面「Firefly 服务器控制台」快捷方式；同时尝试下载 `main` 分支源码（失败不影响使用） |

Releases 中的安装包**同样由脱敏后的占位符源码构建**，不包含任何真实 IP、本地路径、邮箱、SMTP 凭据或签名密钥：

- **Windows 版**：把 `launcher.example.json` 复制为 `launcher.json` 放在 exe 同目录，把 `url` 改成你的服务端地址即可连接；不修改则默认访问 `http://127.0.0.1:8080`。首次启动如果地址不可达，会在内置连接页提示搜索局域网服务器或手填地址，并可同时填写公网地址保存到本机；托盘菜单「设置（服务器地址 / 公网地址）」在不连接服务器时也可打开。
- **Android 版**：APK 里的两个快捷预设仍是 `http://<TAILSCALE_IP>:8080` 与 `http://<LAN_IP>:8080`，但首屏支持「搜索局域网服务器」与「自定义地址」，可直接连接同一 Wi-Fi 下的服务端（UDP 8097）或填写外网 IP / 域名；首屏下方还可以填写「公网地址（可选，保存在本机）」填一次即可。如需快捷预设，请按「[Android 客户端](#android-客户端)」修改源码中的地址后重新构建，并使用你自己的密钥签名。发布包中的 APK 使用新的测试签名密钥（与 v2.0.0 不同），覆盖安装旧版前请先卸载旧版。
- **服务端安装器**：`firefly-server-setup.exe` 内嵌由脱敏源码构建的预编译 `firefly.exe` / `firefly-manager.exe` / `firefly-console.exe`，安装后即为开箱即用：默认 `config.json` 自动生成，普通文件 / 加密文件 / 回收站分别存放在 `C:\Users\<用户名>\FireflyServer\files` / `encrypted` / `trash`（数据目录 `...\data`），可在控制台分别修改三个储存路径。安装器同时下载的源代码来自本仓库 `main` 分支，仅用于参考或自行构建；不下载源码也不影响服务端正常运行。

---

## 安全与隐私说明

1. **仓库中不包含任何真实凭据**：没有 `config.json`、`launcher.json`、数据库、日志、上传文件、FFmpeg 二进制、签名密钥、证书、邮箱地址、SMTP 授权码或真实服务器 IP。
2. **默认账号风险**：首次启动生成 `1 / 1`，务必立即修改；不要在公网暴露未改密码的实例。
3. **明文传输风险**：服务端默认使用 HTTP（8080/8081），Basic Auth 凭据和数据没有传输加密。远程使用建议通过 Tailscale 私有网络访问，或在前面加 HTTPS 反向代理；不要在公网直接裸露 8080/8081 和含敏感数据的 WebDAV。
4. **加密空间密钥**：加密空间密钥与登录密码相关，并以服务端包装密钥的形式保存在 SQLite 中；请限制 `data_dir` 的访问权限并做好备份。重置密码不会破坏已有加密文件，但丢失数据库/包装密钥会导致加密文件无法恢复。
5. **服务端默认监听 `0.0.0.0`**：如只需本机访问，请改为 `127.0.0.1:8080` 并自行通过反向代理对外提供服务；管理器默认仅监听 `127.0.0.1:8090`，不要直接暴露到公网。UDP 8097 的局域网发现只会响应局域网广播探测，返回内容仅包含应用标识、服务器名称与端口；不需要自动发现时可在 `config.json` 中设置 `discovery.enabled: false` 或关闭防火墙 UDP 8097。
6. **文件夹访问密码不是加密**：访问密码只控制「能否进入该文件夹」（bcrypt 哈希存储、服务端内存解锁 12 小时），文件夹内文件本身不加密；需要真正加密请使用「加密空间 / 隐藏到加密文件夹」。公网地址只是保存在本机的展示/分享用地址，不会改变服务端监听或防火墙配置。
7. **第三方组件**：桌面启动器内嵌的 WebView2Loader DLL 等第三方文件遵循其各自许可证（见 `launcher/desktop/internal/webviewloader/sdk/LICENSE.txt`）。

---

## 常见问题排查

| 现象 | 可能原因与处理 |
|---|---|
| 服务端启动报 `create <STORAGE_ROOT>...` 或 `invalid argument` | 使用的是旧版程序/旧配置；新版默认使用 `C:\Users\<用户名>\FireflyServer\...`，残留的 `<...>` 占位符也会自动回退默认路径；如手动填写了非法路径请修正 `config.json` |
| 修改储存路径后原文件不见了 | 修改路径不会自动迁移旧文件，数据库里仍按旧相对路径；请停止服务端把旧目录中的文件移动到新目录（保持 `普通文件/<用户名>/...`、`加密文件/<用户名>/...`、`回收站/<用户名>/...` 的相对结构）后再启动 |
| 打开 `http://127.0.0.1:8080` 页面为空或 404 | 没有先构建前端，或 `server/internal/webui/dist` 里只有 `.gitkeep`；执行 `cd web && npm run build` 后重新构建服务端 |
| 注册时提示邮箱验证码发送失败 | `email.enabled` 未设为 `true`，或 SMTP 主机、账号、授权码仍为占位符 |
| 桌面客户端连不上 | 没有在 exe 同目录或项目根目录放置并修改 `launcher.json`；服务端未启动；防火墙未放行端口。新版客户端会显示内置连接页，可直接搜索局域网或手填地址 |
| 手机端连不上 | 仍使用占位预设；可改用首屏「搜索局域网服务器」或手填服务端地址；确认手机与服务端在同一局域网 / 同一 Tailscale 账号；Windows 防火墙已放行 TCP 8080 |
| 搜索不到局域网服务器 | 服务端是未包含发现功能的旧版本（需更新并重启）；防火墙未放行 UDP 8097（运行 `deploy\fix-firewall.bat`）；设备与服务器不在同一网段或路由器开启了 AP 隔离；普通手机/电脑浏览器中无法自动搜索，请手填地址 |
| 手填外网 IP / 域名连不上 | 需要在路由器或防火墙把服务端 8080 端口映射 / 放行到公网；服务端默认 HTTP 明文，公网使用建议配合 HTTPS 反向代理，或改用 Tailscale |
| `deploy/start.bat` 提示找不到管理器 | 还没构建 `dist\firefly-manager.exe`，或脚本不在 `deploy\` 目录且未替换备用根路径 `C:\path\to\firefly` |
| Android 构建提示找不到 SDK | 设置 `ANDROID_HOME` 指向 Android SDK，或创建未入库的 `launcher/android/local.properties`（`sdk.dir=...`） |
| 管理器显示服务端程序路径为空/启动失败 | 检查 `manager.server_exe` 或确保 `firefly-manager.exe` 与 `firefly.exe` 在同一目录 |
| 服务端安装器下载源代码失败 | 源码下载失败不再影响安装：预编译的服务端/管理器/控制台已同时写入 `%LOCALAPPDATA%\FireflyServer`。如需源码可在网络可用后点「重新安装」或手动 `git clone` |
| 安装器提示写入程序失败 | 先关闭正在运行的「Firefly 服务器控制台」和服务端进程（或停止 `FireflyNetdisk` 服务），再点击「重新安装」 |
| 控制台提示「读取配置失败」或修改公网地址/WebDAV 保存失败 | 控制台没有在默认目录找到 `config.json`，用 `firefly-console.exe -config <config.json 路径>` 启动；保存失败时检查 `config.json` 是否只读或目录权限不足（必要时以管理员身份运行控制台） |
| 控制台点启动/停止/重启服务端后提示失败或「管理员权限请求被取消」 | 已安装 Windows 服务 `FireflyNetdisk` 时需要管理员权限；在弹出的 UAC 窗口点「是」。取消后重新点击即可。未安装服务时以子进程方式启动，需确保 `manager.server_exe` 或配置目录/上级目录中存在 `firefly.exe` |
| 在控制台/管理器保存公网地址后客户端设置页没变化 | 控制台和管理器保存后会自动重启服务端；如果重启失败（如 UAC 被取消）则需手动重启服务端，再打开网盘设置页（或重新进入设置页）重新读取 |
| 没有连接服务器时打不开设置页 | 网页端需使用新版前端构建产物（`/settings`、`/settings/cache` 已支持离线路由）；桌面端可从托盘菜单「设置（服务器地址 / 公网地址）」打开本地设置页，Android 端直接使用首屏内置设置页 |
| 进入带访问密码的文件夹反复提示输入密码 | 解锁状态只保存在服务端内存（12 小时），重启服务端后需重新输入；请确认输入的密码正确（区分大小写） |
| 重复扫描导入仍然出现重复文件 | 需要服务端、前端和数据库迁移均为新版（`files.is_ref` 列由服务端启动时自动迁移）；旧版导入产生过的重复条目需手动删除，之后的导入会跳过已存在的内容 |
| 升级 Android 客户端提示「应用未安装」/签名冲突 | v2.2.0 的签名密钥与旧版 v2.0.0 不同，请先卸载手机上的旧版客户端再安装新版（网盘数据不受影响） |

---

## 许可证

本项目以 **GNU Affero General Public License v3.0（AGPL-3.0）** 发布，详见 [LICENSE](./LICENSE)。
