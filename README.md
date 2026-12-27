# 矩联电子教室 MatrixClass

官网：<https://matrix.nexrin.cc> · 文档：[MatrixClass-Docs](https://github.com/MatrixClass/MatrixClass-Docs) · 下载：[Releases](https://github.com/MatrixClass/MatrixClass/releases)

[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/matrixclass)

矩联电子教室 MatrixClass 是一套面向局域网教室环境的教师端与学生端软件，使用 Go 和 MyGo 原生 UI 开发，采用 KCP/SMUX 进行局域网通信，提供屏幕广播、屏幕监控、课堂消息、文件分发、作业收取、随堂测验、点名签到、远程控制和管控策略等功能。

> [!IMPORTANT]
> **部分安全软件可能把本软件误判为病毒。** 经项目组实测发现，在部分安全软件下会出现被误判为病毒的相关提示。请先把本软件（教师端、学生端安装包与安装目录）添加到杀毒软件的信任区。
>
> 如果加入信任区后仍被拦截，欢迎在 [Issues](https://github.com/MatrixClass/MatrixClass/issues) 中提出具体的杀毒软件名称以及被误杀的详情（软件与版本、拦截的文件、防护日志或截图）。我们会尽可能去联系对应安全软件的客服代表沟通申诉，以便于解除误判。
>
> **1.1.6 及之后的版本暂不提供 macOS 构建。** 因目前 GitHub Actions CI 容量限制（macOS 托管 runner 排队超时被取消），项目组暂时停止发布 macOS 安装包，后续视 GitHub 情况再发布。

![教师端设备视图](docs/images/teacher-device-view.png)

## 核心优势

### 界面简洁，启动快

- 黑白灰原生界面，常用功能集中在顶部导航栏，没有多余装饰
- 原生 UI 直接绘制，不依赖浏览器内核，程序体积小，打开即用
- 学生端平时只显示一条置顶悬浮条，不打扰课堂操作
- 默认窗口尺寸适中，可手动放大，列表区域均支持滚动
- 低分辨率适配：窗口初始尺寸和最小尺寸按屏幕工作区自动收缩，800×600、1024×768 或 1366×768 开 150% 缩放时也能完整显示；设备视图较窄时隐藏长操作提示

### 防止学生伪装与破解

- **可选教师身份绑定**：教师端签名发现广播和连接握手。学生端绑定可信指纹后，会拒绝使用其他密钥的教师端。
- **通信加密**：X25519 密钥交换 + AES-256-GCM 会话加密，组播画面使用每次会话独立密钥，抓包无法查看或篡改内容
- **退出受密码保护**：学生端退出、卸载、进入参数设置都需要首次安装时设置的密码，关闭窗口不能退出；Windows 学生端卸载程序会先弹出密码输入框，用 `%ProgramData%` 里的加盐哈希校验，密码不符或校验程序缺失都会中止卸载（静默卸载需先用 `MATRIXCLASS_UNINSTALL_PASSWORD` 环境变量提供密码，否则同样中止）
- **锁屏难绕过**：黑屏锁屏时拦截系统快捷键，解锁入口默认隐藏，只有输入学生端密码才能本地解锁
- **教师端可重置**：学生忘记或被篡改的密码可由教师端远程重置；右键学生机「修改管理密码...」直接下发新密码（多选可批量统一不同时期部署的密码），立即覆盖旧密码，「重置学生端退出密码」则清空密码让学生机下次重新设置
- **Windows 守护服务难停**：`MatrixClassStudent` 服务在用户桌面拉起学生端，进程被结束或崩溃后自动重启；学生端心跳停止（进程被挂起、卡死，或界面线程卡死「未响应」）超过 20 秒也会被结束重拉；`切换用户` 后会在新的控制台会话重新拉起。服务权限用 SDDL 收紧，`sc stop`、`sc delete`、`sc config`、services.msc 和任务管理器「服务」页都以拒绝访问失败（管理员用 `sc sdset` 自行改写 DACL 仍可绕过，属于提高门槛）。免安装（zip）版没有安装程序：在管理员命令提示符执行 `matrixclass-student.exe -service install` 即可装上同一个服务，`-service uninstall` 卸载（见包内 `README.md`）

### 连接快，丢包少

- 基于 KCP 可靠 UDP 协议，重传更快，局域网内延迟明显低于普通 TCP
- SMUX 多路复用，画面、消息、文件共用一条连接，互不阻塞
- 屏幕广播走组播 + Reed-Solomon 前向纠错，少量丢包可直接恢复，无需重传
- 频道 ID 自动发现教师端，支持多网卡监听，断线后自动持续重连
- 文件分发支持断点续传和失败重试，大文件和文件夹也能稳定送达

## 界面预览

### 教师端

| 屏幕监控 | 文件分发 |
| --- | --- |
| ![屏幕监控](docs/images/teacher-monitor.png) | ![文件分发](docs/images/teacher-file-distribute.png) |
| **远程操作** | **设置** |
| ![远程操作](docs/images/teacher-remote-exec.png) | ![设置](docs/images/teacher-settings.png) |

### 检查更新

- 教师端：默认启动时检查 GitHub 最新正式版，失败时不弹窗。在「设置 → 更新」中可切换更新源、关闭自动检查或手动检查。「关于」中的「检查更新」按钮可跳转到更新页面。
- 学生端：不自动检查更新。右键托盘图标，选择「参数设置」，输入学生端密码验证通过后，点击「检查更新」。仅打开设置不会发起检查。

更新源默认为「GitHub 直连」，也可选择 `ghfast.top`、`gh-proxy.com`、`ghproxy.net` 或自定义 HTTPS 镜像。`ghfast.top` 和 `ghproxy.net` 用于加速下载，版本查询仍直连 GitHub。自定义地址需支持在完整的 GitHub API 和发行文件网址前添加镜像前缀。保存后下次仍使用所选来源。

发现新版后，独立窗口会显示更新日志。点击「下载并验证安装包」可以为本次下载单独选源。预置镜像失败时会尝试直连和其他预置镜像，直连和自定义镜像不会自动切换。下载中可查看速度、剩余时间和已复用的数据量。中断后重新下载会复用已校验的数据块，更新缓存超过 14 天后会在下次下载时清理，不删除你保存的安装包。

保存工作后点击「打开安装程序」，按系统提示完成安装。Windows 可在安装向导中启动新版；Linux 使用桌面系统关联的包安装器；macOS 打开 DMG 后将应用拖到「应用程序」替换旧版。更新记录中的「已请求系统安装」不代表安装成功，请重启后检查版本。检查或下载失败时，可[前往官网下载](https://matrix.nexrin.cc/download)或使用[备用入口](https://matrix.nexrin.cc/download.html)。

### 学生端

连接不上时，先确认教师端已完成登录、两端频道 ID 一致。默认通过 UDP 39101 接收教师广播，也会主动向教师端 UDP 39100 请求同频道的发现信息。若教室限制广播，可在学生端「参数设置」验证密码后填写教师机局域网 IPv4 地址，点击「保存并重连」，留空恢复自动发现。主动发现需要两端都升级，不能绕过网络隔离、端口限制或已绑定的教师指纹。

**课堂悬浮条**：平时置顶在屏幕顶部，自动收起，鼠标靠近时展开。

![学生端悬浮条](docs/images/student-bar.png)

| 点名签到 | 作业提交 |
| --- | --- |
| ![点名签到](docs/images/student-checkin.png) | ![作业提交](docs/images/student-homework.png) |

**黑屏锁屏**：左下角可举手，连点五下中间文字才会出现密码解锁入口。

![黑屏锁屏](docs/images/student-lock.png)

## 项目结构

```text
cmd/teacher        教师端程序
cmd/student        学生端程序
internal/core      核心接口和领域模型
internal/media     屏幕、音频、视频编码和录课
internal/transport KCP、SMUX、发现和重连
internal/filetransfer 文件分发和作业传输
internal/control   远程输入、锁屏、进程和网络策略
internal/ui        教师端、学生端和演示界面
packaging          Windows、Linux、macOS 发布文件
scripts            构建、打包和验证脚本
third_party/mygo   项目使用的 MyGo 本地副本
tools              构建辅助工具
```

工作区目录：`repo/` 存放源码，`release/` 存放发行包，`doc/` 存放文档，`other/` 存放临时验证产物。

## 主要功能

### 教师端

- 独立的登录窗口：启动先弹出登录/频道选择小窗，登录成功后关闭它再打开主界面（关闭登录窗即退出）；数字频道 ID 和教师账号登录
- 设备视图、屏幕监控、分组管理和批量操作
- 屏幕广播、监控画质和帧率设置
- 课堂消息、点名签到和随堂测验发布
- 随机抽人：可选在线或已签到范围，同一轮不重复，抽中后一键提示学生端
- 点名签到页：主界面的「点名签到」页签，顶部显示点名中/未开始、已签到/应到、未签到机位与离线台数，提供发起点名、提醒未签到、结束点名、下课；下方一行当前班级与人数（「管理班级...」打开班级管理弹窗查看/编辑名单）以及与设备视图相同的机位卡片，卡片显示签到填的姓名、学号、班级
- 下课：点名卡片「下课」按钮结束本轮并清空学生姓名、学号、班级（教师端与学生端都清），下一节课从匿名状态开始
- 班级名单：设置 → 课堂里粘贴或从文本/CSV/Excel(.xlsx) 文件导入（可下载 Excel 模板，只有表头，不含示例学生，名单全部由教师自行填写导入），发起点名时下发给学生端
- 管理班级：设置 → 课堂 →「管理班级...」可新建/编辑/删除多个班级并激活其中一个（激活班级的名单即当前名单），名单可粘贴或从文本/CSV/Excel(.xlsx) 导入
- 网络参数：设置 → 网络 →「传输与广播」可设绑定网卡（重启生效）、网络许可时间（秒）、组播广播限速（Kbps）、最大数据包大小（字节）、屏幕广播帧速率与图片质量，参考极域电子教室「网络」选项页的做法
- 文件及文件夹分发，显示进度并支持重试
- 作业收取、保存目录选择和提交结果查看
- 远程打开学生端控制面板程序
- 按路径启动程序，执行 CMD 或 PowerShell 命令
- 远程控制、锁屏、扬声器和麦克风音量控制
- 管控策略编排、下发和撤销
- 右键学生机单机「禁止上网 / 允许上网」，叠加在班级策略之上，重连自动恢复禁网状态
- SQLite 持久化教师端配置和课堂数据

**网站策略配置**：学生端运行时提供本机 HTTP 代理 `127.0.0.1:39104`。班级的网站规则不会自动修改系统代理，需要在受管浏览器的代理设置中，将 HTTP 和 HTTPS 均配置为使用该 HTTP 代理。请先在一台学生机验证正常访问、禁止访问和撤销；停止学生端或卸载前恢复原有代理配置，否则浏览器可能无法联网。此代理只检查经它发起的新请求或连接，不覆盖直连应用、已建立的 HTTPS 隧道或代理例外。

**单机「禁止上网」**：右键学生机选择「禁止上网」，该学生在班级策略基础上额外拒绝所有域名（不再按网站白／黑名单放行）。Windows 学生端还会把当前用户的系统代理（WinINET）切到 `127.0.0.1:39104`，Edge、Chrome 等跟随系统代理的程序都会被拦截；原代理设置保存在学生端数据目录的 `netblock-proxy.json`，「允许上网」、撤销管控策略或学生端下次启动时自动还原（若禁网仍在，重新注册后会再次下发）。Firefox 等自带代理设置的程序不受系统代理影响；非 Windows 系统只有本地代理生效，教师端回执显示「已禁网（仅代理）」，Windows 显示「已禁止上网」。

教师端再次打开“管控策略”可查看逐台回执。“代理已加载”仅表示规则已装入本机代理，不表示浏览器已配置；“网站代理不可用”请检查端口占用。旧版学生端不回传结果，显示“等待回执”。

### 学生端

- 安装完成后自动启动
- 首次启动设置退出密码和数字频道 ID
- 断线后持续自动重连并显示连接状态
- 托盘参数设置需要退出密码验证
- 接收屏幕广播、课堂消息、文件和随堂测验
- 教师发起签到时弹出独立窗口：教师端在「设置 → 课堂 → 班级名单」导入名单（一行一条 `学号,姓名,班级`）后，学生从名单选自己签到；不在名单时可切换手动填写班级和姓名
- 悬浮条标题显示 `设备名 (学号)`，签到后为签到填写的学号，未签到时显示 `设备名 (未签到)`
- 参数设置可改设备名称（默认取主机名），教师端设备列表显示该名称；教师端右键在线设备「修改设备名称...」可远程改名，学生端保存并重新注册
- 批量改名：多选设备后右键「批量(N台) 修改设备名称...」，弹窗逐台列出在线设备并各填一个新名称（留空或未改动的不变，离线设备不列出）
- 教师发起收取作业时弹出独立提交窗口
- 文件接收队列显示下载进度并支持失败重试
- 退出和卸载学生端需要密码验证

## 技术栈

- **语言**：Go
- **界面**：MyGo 原生 UI，构建标签为 `nexlab_nowebview`
- **网络**：KCP ARQ、SMUX、UDP 广播发现、组播和 KCP 回退
- **安全**：Ed25519 教师身份签名、X25519 密钥交换、AES-256-GCM 会话加密
- **视频**：屏幕采集、Tile-Delta/Zstd 和平台硬件编码
- **音频**：Windows WASAPI、Linux PipeWire/PulseAudio、macOS CoreAudio
- **数据**：SQLite
- **录课**：`.nxlr` 课堂录制格式
- **平台**：Windows amd64/arm64、Linux amd64/arm64/loong64、macOS amd64/arm64

## 本地开发

以下命令均在 `repo` 目录执行。需要 Go `1.27.3` 或兼容版本；Windows 构建 NSIS 安装包需要 `makensis.exe`。

### 测试

```powershell
go test -tags nexlab_nowebview -count=1 ./...
```

Linux CI 没有真实桌面、音频设备或 PipeWire/PulseAudio 时，测试会根据环境能力跳过硬件依赖部分，但仍执行协议、编码、传输和业务逻辑测试。

### Windows 构建和演示

```powershell
New-Item -ItemType Directory -Force dist | Out-Null
go build -tags nexlab_nowebview -ldflags "-H windowsgui" -o dist\matrixclass-teacher.exe .\cmd\teacher
go build -tags nexlab_nowebview -ldflags "-H windowsgui" -o dist\matrixclass-student.exe .\cmd\student

dist\matrixclass-teacher.exe --demo
dist\matrixclass-student.exe --demo
```

### Linux 构建

```powershell
.\scripts\build-linux.ps1
.\scripts\build-linux-package.ps1
```

默认生成 Linux `amd64`、`arm64` 和 `loong64` 二进制及 tar.gz 包。发行版包可在 Linux 主机或已配置 WSL 的 Windows 主机中生成：

```powershell
.\scripts\build-linux-distro-packages.ps1 -OutputDir dist\linux -Architecture amd64
```

发行版包按角色拆分：教师机安装 `matrixclass-teacher`，学生机安装 `matrixclass-student`（安装后立即启动；系统级 systemd 服务开机即起并守护学生端，另有 `/etc/xdg/autostart` 桌面登录自启；卸载需要退出密码）。文件名形如 `matrixclass-student_1.1.0_amd64.deb`、`matrixclass-student-1.1.0-1.x86_64.rpm`。

### macOS 构建

```powershell
.\scripts\build-darwin.ps1
.\scripts\build-darwin-package.ps1
```

构建脚本会生成 Intel、Apple Silicon 和 Universal 2 二进制。未签名版本需要在 macOS 上处理系统安全提示和隐私权限。

> 受 GitHub Actions CI 容量限制（macOS 托管 runner 排队超时被取消），1.1.6 及之后的版本暂不发布 macOS 构建，后续视 GitHub 情况再发布。

### 全平台发行构建

```powershell
.\scripts\build-all.ps1 -Version 0.1.0
```

发行结果位于 `dist/release`，同时生成 `SHA256SUMS.txt`。Windows 发行包包含教师端和学生端独立 NSIS 安装程序；学生端安装成功后自动启动。`-IncludeCompileOnly` 可额外生成仅编译验证目标，这些目标不属于正式发布平台。

## 平台能力说明

Linux 支持 KCP/SMUX 网络、文件传输、课堂消息、Linux Shell 远程命令、XDG `.desktop` 应用列表、X11 屏幕采集、X11 远程输入和桌面锁定。

- X11 屏幕采集和远程输入需要 `DISPLAY`、`libX11.so.6` 和 `libXtst.so.6`。
- Wayland 会明确提示需要桌面授权，不伪造为无授权屏幕采集。
- 音频功能需要 PipeWire 或 PulseAudio 命令及对应设备。
- 局域网发现可能需要开放 UDP 广播/组播和 KCP 监听端口。
- LoongArch64 已纳入构建目标，但仍应在真实龙芯 Linux 桌面环境验证 UI、屏幕采集和音频能力。

macOS Intel 和 Apple Silicon 均提供构建目标，Universal 2 包同时包含 `amd64` 与 `arm64`。屏幕录制、麦克风、辅助功能和远程输入必须在系统设置中授权。没有 Apple Developer 证书时生成的应用和 DMG 不带 Apple 签名与公证。

## 教师身份与通信安全

同一网段里，任何人都可能运行一个教师端。为防止冒充的教师端控制学生机：

- 教师端首次启动时，在数据目录生成 Ed25519 身份密钥 `teacher-identity.key`。在「设置 → 网络」切换「启用教师端身份指纹验证」，保存后重启教师端生效。默认关闭，开启后可查看或复制指纹。
- 教师端对发现广播签名；每个学生连接都要先完成握手，由教师端用身份密钥签名。之后控制、媒体和文件流量全部用 AES-256-GCM 加密。组播画面使用每次启动随机生成的密钥，只通过已认证的通道下发。
- 双端升级后，关闭时未绑定的学生端不自动保存指纹，无法据此区分同频道的冒充者；开启时首次连接自动绑定（TOFU），指纹保存在 `trusted-teacher.txt`。开关不会清除或绕过已绑定的指纹，也不会关闭通信加密。任一端为旧版时仍按旧版首次绑定逻辑处理。
- 在共享网络里，建议预先固定指纹：首次设置界面或「参数设置」里填写教师端指纹，或批量部署时使用 `student -teacher-fingerprint XXXX-...`。
- 多台教师机共管同一课堂时，把 `teacher-identity.key` 复制到其他教师机。更换密钥后，需在学生端参数设置中清空或更新指纹。

注意：密钥文件等同于课堂控制权，请勿外传。学生端以普通用户身份运行时，仍可能被拥有本机管理员权限的人修改信任文件。

## CI 与 Pull Request

GitHub Actions 在 push 到 `main` 和创建或更新 Pull Request 时运行：

- Go 全量测试
- Linux `amd64`、`arm64`、`loong64` 构建
- Windows `amd64`、`arm64` 构建
- macOS `amd64`、`arm64` 构建

汇总检查名称为 `CI / test-and-build`。仓库管理员应在 GitHub 分支保护规则中将该检查设置为必需，并禁止未通过检查的 Pull Request 合并。

## 路线图

近期排期、论坛收集的需求池以及明确暂不支持的能力见 [docs/roadmap.md](docs/roadmap.md)。

## 发布目录

源码仓库只提交源代码、构建脚本和必要资源。发行包放在工作区根目录的 `release/`，适配计划和测试矩阵放在 `doc/`，临时构建产物放在 `other/`，避免把大体积二进制和本地验证文件提交到 Git。

## 许可证

本项目基于 [GNU General Public License v3.0](LICENSE) 开源。你可以自由使用、修改和分发本软件；分发修改后的版本时，必须同样以 GPLv3 协议公开源代码。
