# MatrixClass Linux 发布包

本目录由 `scripts/build-linux-package.ps1` 或 `scripts/build-linux-package.sh` 生成可分发的 Linux 目录包和 `tar.gz` 包。

支持的目标架构（MyGo 提供原生 UI 后端，正式发布）：

- `amd64`：x86_64
- `arm64`：aarch64
- `loong64`：LoongArch64（龙芯）

仅编译验证（不发布）：`riscv64`、`386`、`arm`（GOARM=7）。本项目内置的 MyGo v0.9.2 fork 已加入 LoongArch64 的 Linux 后端构建条件，并补齐视频 `memfd_create` syscall 常量；龙芯桌面端仍需在真实 LoongArch Linux 机器上验证 GTK/WebKitGTK、OpenGL、屏幕采集和音频依赖。

安装包中包含教师端、学生端、`.desktop` 启动项、SVG 图标和可选的 user-level systemd 模板。安装脚本默认使用 `/opt/matrixclass` 保存真实二进制，使用 `/usr/local/bin` 提供命令入口；可通过 `PREFIX`、`BINDIR`、`DESKTOPDIR`、`ICONDIR`、`DATADIR`、`CONFIGDIR` 和 `LOGDIR` 覆盖路径。

配置、数据库、日志和接收文件默认保存在用户目录下，不随卸载删除：

- 数据：`$XDG_DATA_HOME/matrixclass`，默认 `~/.local/share/matrixclass`
- 配置：`$XDG_CONFIG_HOME/matrixclass`，默认 `~/.config/matrixclass`
- 日志：`$XDG_STATE_HOME/matrixclass`，默认 `~/.local/state/matrixclass`

执行 `uninstall.sh` 卸载前会启动学生端密码验证；验证失败或取消都会中止卸载。直接删除文件或使用管理员权限绕过卸载脚本不属于受保护的卸载流程。

`INSTALL_SYSTEMD=1` 时会安装 `matrixclass-teacher.service` 和 `matrixclass-student.service` 到用户 systemd 目录，但不会自动启用。模板中的 `%h/.local/bin/...` 适用于将程序放在用户目录的场景；系统级 `/opt` 安装请通过桌面启动项、系统级学生端服务或自行调整 `ExecStart`。

以 root 运行 `INSTALL_SYSTEMD=1 ./install.sh`（且使用默认的 `/opt/matrixclass`）时，还会把 `matrixclass-student-system.service` 安装为 `/etc/systemd/system/matrixclass-student.service` 并 `enable` + 启动；`uninstall.sh` 会停用并删除它。

发行版包：在 Linux 主机执行 `scripts/build-linux-distro-packages.sh dist/linux amd64`。存在 `dpkg-deb` 时生成 `.deb`，存在 `rpmbuild` 时生成 `.rpm`；工具缺失会清晰跳过，不代表安装包已经生成。Windows PowerShell 脚本仅在检测到 WSL 时调用上述脚本。

发行版包按角色拆分：

- `matrixclass-teacher`：只包含教师端，安装到教师机。
- `matrixclass-student`：只包含学生端，安装到学生机。安装后会在已登录的桌面会话中立即启动，并写入 `/etc/xdg/autostart` 实现登录自启；同时安装系统级 systemd 服务 `matrixclass-student.service`（`/lib/systemd/system` 或 `%{_prefix}/lib/systemd/system`），`enable` 并立即启动：开机即起、不依赖桌面登录，由 `/opt/matrixclass/matrixclass-student-helper supervise` 每 2 秒检查真实用户的图形会话（跳过登录界面 greeter 和锁屏会话），学生端缺失或被结束/崩溃就重新拉起。卸载前通过 `matrixclass-student-helper verify` 调用学生端退出密码验证，失败则中止卸载；升级不需要密码（升级时先停服务和学生端，装完再重启服务）。

文件名：`matrixclass-<role>_<version>_<debarch>.deb`、`matrixclass-<role>-<version>-1.<rpmarch>.rpm`。两个包都声明替代旧的合并包 `matrixclass`。

图标策略：当前提供可缩放 SVG，桌面环境可直接使用；PNG 多尺寸导出需要 `rsvg-convert` 或 `inkscape`，未安装时不自动伪造 PNG。发布前可生成 `64/128/256/512` PNG 并放入对应 `hicolor/<size>x<size>/apps/` 目录。

X11 屏幕采集与远程输入需要可用的 `DISPLAY`、`libX11.so.6` 和 `libXtst.so.6`；Wayland 当前会明确提示需要桌面授权，尚未宣称支持无授权采集。局域网发现可能需要允许 UDP 广播/组播和 KCP 监听端口。
