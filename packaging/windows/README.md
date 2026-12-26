# MatrixClass Windows 发布包

本目录由 `scripts/build-windows.ps1` 或 `scripts/build-windows.sh` 生成，内含：

- `matrixclass-teacher.exe`：教师端
- `matrixclass-student.exe`：学生端

两个程序均为 `-H windowsgui` 构建的纯 Go GUI 程序（`CGO_ENABLED=0`，`-tags nexlab_nowebview`），启动时不弹出控制台窗口，无需安装运行库，解压即可运行。

## 支持架构

| 包名 | 架构 | 说明 |
| --- | --- | --- |
| `matrixclass-windows-amd64.zip` | x64 | Windows 10 1809+ / Windows 11 |
| `matrixclass-windows-arm64.zip` | ARM64 | Windows 11 on ARM（骁龙等），原生运行 |

Windows release 还提供教师端和学生端独立的 NSIS 安装程序：

- `matrixclass-teacher-windows-amd64-<version>-setup.exe`
- `matrixclass-student-windows-amd64-<version>-setup.exe`
- `matrixclass-teacher-windows-arm64-<version>-setup.exe`
- `matrixclass-student-windows-arm64-<version>-setup.exe`

教师端和学生端安装到独立目录，并创建各自的桌面和开始菜单快捷方式。学生端卸载前必须通过退出密码验证。

学生端安装完成后会自动启动学生端程序。

`windows/386`（32 位）可以编译，但 MyGo 没有 32 位原生 UI 后端，程序启动即报 `not supported yet`，因此不发布。

## 首次运行

- 程序未做 Authenticode 代码签名，SmartScreen 可能提示“已保护你的电脑”，点击“更多信息 → 仍要运行”。
- 首次启动时 Windows 防火墙会询问网络访问权限，请允许“专用网络”，否则局域网发现（UDP 广播/组播）和 KCP 连接会失败。
- 命令行参数（如 `--demo`、`--channel`、`--listen`、`--teacher`）可在快捷方式“目标”中追加。

## 免安装（便携）版安装学生端守护服务

免安装版默认没有守护服务：学生端被结束就退出，也不开机自启。要像安装版一样守护，在**管理员命令提示符**里执行：

```bat
cd /d D:\MatrixClass
matrixclass-student.exe -service install
```

- 成功后服务 `MatrixClassStudent` 为自动启动，开机（或用户登录）后在桌面会话拉起学生端；学生端被结束、挂起超过 20 秒或切换用户后自动重新拉起。
- 卸载：`matrixclass-student.exe -service uninstall`（停止并删除服务），再删除程序目录即可；密码记录在 `%ProgramData%\MatrixClass`，需要清理时一并删除。
- 服务记录的是程序的绝对路径：**移动或改名程序目录后要重新执行 `-service install`**，否则服务找不到程序。
- 程序目录必须放在本机磁盘、开机时就存在（不要放 U 盘或网络共享），且**登录学生端的普通用户要对目录有写权限**；否则学生端的频道、设备名称、日志会写到 `%AppData%\MatrixClass` 而不是目录里（数据不再随目录便携）。
- 退出密码始终存在 `%ProgramData%\MatrixClass\student-exit-password`（整机一份，不随目录移动），由服务写入，不需要 UAC。
