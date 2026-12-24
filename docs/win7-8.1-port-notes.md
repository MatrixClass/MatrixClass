# Windows 7 / 8.1 适配方案（实测）

日期：2026-12-23。结论基于本机用 Go 1.20.14 实际编译全项目 + 静态审查 mygo Windows 后端的 API 使用，**未在真实 Win7/8.1 机器上运行**。

## TL;DR

**不要回退 Go 版本。用补丁版工具链（thongtech/go-legacy-win7 或 XTLS/go-win7）保持 Go 1.27.3 编译，代码几乎零改动；剩余工作是运行时行为验证 + 个别优雅降级补丁。**

## 为什么不能回退 Go 1.20（实测）

用 go1.20.14 把 go.mod/mygo 的 `go 1.27.3` 改成 1.20 后编译全部 internal 包，剩余硬伤：

| 缺失 | 位置 | 量 |
|---|---|---|
| `crypto/hkdf`（Go 1.24+） | internal/transport/handshake.go | 2 处调用，手写 shim 可解决 |
| `context.AfterFunc`（Go 1.21+） | internal/filetransfer、transport、updates | 12 处，可写本地 helper |
| x/sys v0.50 / modernc libc 声明 `go 1.26` | 依赖 | 降级依赖版本即可 |
| **vendored mygo + klauspost 全家**用 `iter`/`weak`/`encoding/json/v2`/`cmp`/`maps`/`slices`/`structs` | third_party/mygo | **553 处、476 个文件** |

最后一项意味着要 fork 并大改 mygo——UI 框架整个是它，不可行。Go 1.20 路线判死。

## 可行路线：补丁版工具链

两个维护中的项目，都通过改 Go runtime 而非改应用代码来恢复 Win7/8/8.1：

- **thongtech/go-legacy-win7**（首选）：Go 1.27 系，官方测试矩阵覆盖 Win7 7600（免更新）→ Win8.1 9600 → Win11，补丁表公开（PE 头改 6.1、ProcessPrng→RtlGenRandom、LOAD_LIBRARY_SEARCH_SYSTEM32 回退、WSA_FLAG_NO_HANDLE_INHERIT 回退、FAT32/网络目录枚举回退等），并保留了运行时探测回退而非盲 revert。
- **XTLS/go-win7**：1.27.x main / 1.26.x check，Win7 SP1 + 2016-04 前更新为基线，长期维护承诺到 1.30.x。

用法：把补丁版 SDK 当普通 Go SDK 用（GOROOT 指过去），项目源码与 go.mod 一行不改，CI 把 setup-go 换成下载该 SDK 即可。

## 运行时层面的 Win7/8.1 风险点（mygo 审查结果）

| API | 系统要求 | Win7/8.1 上的行为 |
|---|---|---|
| `SetProcessDpiAwarenessContext` | Win10 1703 | `has(proc)` 守卫，失败静默跳过 ✓ |
| `GetDpiForWindow/GetDpiForSystem` | Win10 1607 | `has()` 守卫 ✓；8.1 有 shcore `GetDpiForMonitor` ✓ |
| `DCompositionCreateDevice`(dcomp.dll) | Win8 | `Find()` 失败 → composition() 打日志并退避重试；**需实测**无 DComp 时窗口是否仍正常呈现（WARP/软件路径存在）⚠ |
| D3D11 device | FL 11.0/10.1/10.0 + WARP fallback | Win7 平台更新后 ✓；老 GPU 只到 FL 10.0 也可创建 |
| `GetPointerTouchInfo`(WM_POINTER) | Win8 | Win7 无 WM_POINTER 消息，处理器收不到消息即无害；鼠标路径独立 ✓ |
| `WindowsCreateString`(combase，nowplaying) | Win8 | 可选功能，调用失败应降级 ⚠ 需验证 |
| WASAPI 音频 | Vista+ | ✓ |
| WebView2 | — | 未使用（构建带 `nexlab_nowebview`，WebView2 不进依赖）✓ |
| DwmFlush | Vista+ | ✓ |
| CreateDXGIFactory1 | Win7 + 平台更新 | ✓ |

## 落地进展（dev-win7 分支）

已提交的改动，未改 go.mod、未改 `go` 指令：

1. **CI 构建矩阵包含 win7**（`.github/workflows/ci.yml`）：`build-targets` 的 matrix 里加了 `windows/amd64 + toolchain: legacy` 一项，该行跳过 setup-go、改装 `go-legacy-win7-1.27.3-1.linux_amd64.tar.gz`（校验 sha256 `069cedda…`）到 `/usr/local/go-legacy-win7`，产物 artifact 名 `win7-amd64`；其余目标沿用标准 Go。打包 job（`package-windows` / `package-linux` / `package-macos`）`needs: build-targets`，下载 `build-targets` 的二进制 artifact 后只做打包（windows 传 `-SkipBuild`，linux/darwin 传 `SKIP_BUILD=1`，darwin 用 `lipo` 合成 universal），不再重复编译；`installer-windows` 含 win7 的 setup 与 zip。
2. **Win8+ / Win10-only API 无守卫调用补洞**（这些调用在 Win7 上会因 LazyProc 找不到符号直接 panic）：
   - `third_party/mygo/internal/windows/menudraw.go`：`menuFace` 里 `SystemParametersInfoForDpi`（Win10 1607+）加 `has()` 守卫，缺失时沿用默认 Segoe UI 12 号菜单字体。
   - `third_party/mygo/internal/windows/nowplaying.go`：`mediaControls` 开头检查 `combase.dll` 的 `WindowsCreateString` / `RoGetActivationFactory` 是否可用（Win8+ 才有 WinRT），缺失则直接返回 0（无媒体控制，不影响其它功能）。
3. **Release 增加 `build-windows-win7` job**（`.github/workflows/release.yml`）：windows-latest 上下载 `go-legacy-win7-1.27.3-1.windows_amd64.zip`（校验 sha256 `cb9c8e50…`），用其跑 `scripts/build-windows.ps1 -Architectures amd64` 输出到 `dist/win7`，收集时改名为 `matrixclass-win7-amd64.zip`、`matrixclass-{teacher,student}-win7-amd64-<ver>-setup.exe`，作为 `release-windows-win7` artifact 进 `publish`；发布说明表格加 Win7 行。与标准 `windows-amd64` 产物同名会冲突，故用 `win7` 命名区分。
4. **标准安装程序加 Windows 10 版本检查**（`packaging/windows/matrixclass-role.nsi` `.onInit` 用 WinVer.nsh `${AtLeastWin10}`，低于 Win10 弹框并 Abort）；`build-windows.ps1 -LegacyWindows` 给 win7 包传 `/DLEGACY_WINDOWS` 跳过该检查。本机用 NSIS 3.10 makensis 实测四种组合（teacher/student × 有无 `LEGACY_WINDOWS`）均可编译。
5. **Win7 实机(VM)测试后修的三个问题**：
   - **GPU 渲染**（`third_party/mygo/internal/gpu/d3d11/d3d11.go`）：`flipModel()` 用 `RtlGetNtVersionNumbers` 判定 Windows 8+；Win7 上 `newRenderer` 直接报错，UI 走内存绘制，`makeGPU` 首次失败后不再周期性重试。Win7 VM 实测日志只有 `drawing without the GPU: d3d11: the flip-model swap chain needs Windows 8 or later`，界面/广播正常。
   - **单实例锁**（`third_party/mygo/single_instance.go`）：新增 `singleInstanceCanForward()`（临时 Unix socket 探针）——Win7/8.1 无 AF_UNIX 时首实例只持文件锁、不启监听；后启动实例拿不到锁即返回 false 退出（不再无限等待锁）。Win7 VM 实测连启两次仅 1 个 student 进程。
   - **更新包选择**（`internal/updates/check.go`、`view.go`）：`Release` 解析 GitHub API `assets`；`installer()` 在 Win7 下若 release 没有对应 `win7` 安装包则返回空，更新窗口提示"当前版本暂未提供 Windows 7 / 8.1 安装包，请前往官网下载。"并只显示官网下载入口。`TestReleaseHasAsset` 覆盖。

审查后确认已自带守卫/可安全降级的点：DPI（`GetDpiForWindow/System`、`GetDpiForMonitor`、`AdjustWindowRectExForDpi`、`GetSystemMetricsForDpi` 均有 `has()` 守卫）、DirectComposition（`Find()` 失败退避重试，普通窗口走 GDI 绘制路径）、`IDXGIOutput1::DuplicateOutput`（失败回退 GDI 抓屏）、`d3dcompiler_47.dll` 缺失时用预编译 shader（`shaders.go`）。

## 执行清单

1. 在本机装 go-legacy-win7 SDK，原样构建 `cmd/teacher`、`cmd/student`（预期一次通过，因为 go.mod 不动）。
2. 找一台 Win7 SP1 / 8.1 实机或 VM：教师端+学生端跑通连接（KCP/多播在 Win7 的 UDP 栈上验证）。
3. 实测点：窗口是否渲染（无 DComp 时）、音频、DPI 显示、锁屏/远程桌面控制、SQLite 存储。
4. 对第 3 步暴露的降级缺口，在 mygo 里补 `has()` 守卫或功能开关（预期极少量改动）。
5. CI：build-targets 增加一个用补丁 SDK 的 job，产出 `*-win7.zip` 发布物。

## 风险

- 补丁工具链是社区维护，非官方 Go；已知限制：race detector 不可用、CGO/FIPS 无保证（本项目 CGO_ENABLED=0，不受影响）。
- Win7 无更新版（7600 无 SP1）只在 go-legacy-win7 声称支持；go-win7 要求 SP1+更新。目标机房机器建议至少 Win7 SP1。
- 本文档未含实机验证，第 2–3 步是真正的验收关口。
- Win7 客户端的自动更新已按 OS 版本选择安装包（`internal/updates/legacy_windows.go` 用 `RtlGetNtVersionNumbers` 判断 major<10，`installer()` 走 `win7` 文件名）；教师端启动即查、学生端在「参数设置 → 检查更新」触发。Win7 VM（快照 post-scan-2026-12-20）实测 v1.1.4：两端更新窗均显示「当前版本暂未提供 Windows 7 / 8.1 安装包，请前往官网下载。」、无「下载并验证安装包」按钮，仅官网下载链接 + 稍后再说。
- 签名覆盖：`internal/updatepkg/package_test.go` 的 `TestSignedWindows7Download` 覆盖 win7 文件名签名+下载；本机用 `tools/signupdates` 对含全部 windows/win7 产物的目录实签一次，`updates.json` 正确收录 3 个 win7 文件（teacher/student setup + zip）。
- 学生端无边框窗口在 Win7 会露出 Aero 玻璃边框：无边框窗口带 `WS_THICKFRAME`（可调整大小）时 Win7 画出玻璃框，Win10 被 `frameBorder` 吃掉看不出来。改用库选项 `DisableResize: true`（不写 `SetResizable(true)`），Win7 实测悬浮条（收起/展开/课堂消息模式）、课堂消息提醒、连接状态窗均无 Aero 边框；悬浮条在所有模式下不再可调大小（Win10 同理）。
- 悬浮条在 Win7/8.1 上没有逐像素 alpha（无 DirectComposition），圆角外像素呈黑点：Win7/8.1 上视图改画直角（`floating_bar.go` 用 `updates.LegacyWindows()` 把 `Radius(10)/Radius(5)` 置 0），圆角轮廓改由窗口区域裁剪实现（`internal/ui/student/barregion_windows.go`，`SetWindowRgn` + `CreateRoundRectRgn`，坐标取自 `syncWindowOnMain` 的窗口尺寸与半径；切到聊天/签到等模式清掉区域）。区域裁剪边缘无抗锯齿；尺寸按 96 DPI 当像素用。Win7 实测收起/展开/贴边三态圆角、无黑角，Win10 仍走 alpha 圆角。
- 学生端网络影院在 Win7/8.1 上用不了 mygo 的 Windows 视频引擎：它调 `MFCreateDXGIDeviceManager`（Win8+ 才有），Win7 报 `视频流打开失败`。Win7 自带 H.264 解码（msmpeg2vdec.dll），不用装编码器；`third_party/mygo/ui/video/mf7_windows.go` 改用 Media Foundation Source Reader（mfreadwrite.dll）解 NV12 到内存按墙钟播放，Win7 实测影院窗口模式出画面。声音走另一路 Source Reader 解 PCM 交给 mygo audio 播放；seek 用 GUID_NULL 时间格式（先前传了全 F 的 GUID 导致 `cannot seek`）。中途加入时注册推送的影院状态可能早于窗口创建而丢失：`SetTheatreState` 在 `w == nil` 时暂存到 `theatrePending`，`AttachWindow` 后重放。

- 屏幕监控 Win7 版是占位图（紫蓝渐变网格 + 左侧亮条）：Win7 上回退到 GDI 抓屏时 `GetDIBits` 会间歇返回 0 行（DXGI 失败后 `captureGDI` 走 `GetDIBits`；实测 4 次里 2 次返回 0，`media: drawing without the GPU` + 直接看到 `renderSyntheticRGBA` 的图案）。`internal/media/capture_windows.go` 的 GDI 路径改用 `CreateDIBSection` 建 top-down 32bpp DIB、`BitBlt` 直接写进 DIB 内存再 `bgraToRGBA`，不再调用 `GetDIBits`。Win7 VM 实测 `backend=gdi 320x170 px0=[2 64 163 255]`，教师端监控卡片显示真实 Win7 桌面。
- Win7 Aero 性能提示框（「是否要更改配色方案来提高性能？」）：参考极域 `libTDDesk2.dll` 的 `DwmEnableComposition(0)`（抓屏启动时关、结束时 `(1)` 恢复）。新增 `internal/platform/composition_windows.go` 的 `PreferBasicTheme()`（`major<10` 才调 `dwmapi!DwmEnableComposition(0)`，返回的 `restore` 调 `(1)`；Win8+ no-op、非 Windows 空实现），`cmd/student/main.go` 与 `cmd/teacher/main.go` 在拿到单实例锁后调用并 `defer` 恢复。Win7 VM 实测：启动后 `DwmIsCompositionEnabled` 1→0、`CurrentTheme=basic.theme`、任务栏变 Basic 不透明；重启 + 学生端开机自启（HKCU Run）后登录不再弹性能提示框（只出现「配色方案已更改为 Windows 7 Basic」气泡），教师端屏幕监控正常显示该桌面。
