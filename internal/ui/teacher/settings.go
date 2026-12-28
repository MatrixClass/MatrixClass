package teacher

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"golang.org/x/text/encoding/simplifiedchinese"

	"nexlab/internal/core"
	"nexlab/internal/protocol"
	"nexlab/internal/transport"
	"nexlab/internal/ui/theme"
	"nexlab/internal/updatepkg"
	"nexlab/internal/updates"
)

// openSettings shows the settings modal with the channel draft reset.
func (a *App) openSettings() {
	a.syncClassBook()
	a.updateDraft = updates.NewSource(a.updatePrefix)
	a.updateProxyDraft = a.updateProxy
	a.autoCheckDraft = a.autoCheck
	a.fingerprintDraft = a.fingerprintEnabled
	a.channelInput = a.persistedChannel()
	a.settingsTab = settingsTabClassroom
	a.settingsSnapshot = settingsDraft{
		collectSaveDir: a.collectSaveDir,
		useMulticast:   a.useMulticast,
		monitorQual:    a.monitorQual,
		monitorFPS:     a.monitorFPS,
		roster:         a.rosterInput,
		bindAddr:       a.bindAddr,
		offlineTimeout: a.offlineTimeout,
		maxRateKBps:    a.maxRateKBps,
		mcastChunk:     a.mcastChunk,
		broadcastFPS:   a.broadcastFPS,
		broadcastQual:  a.broadcastQual,
	}
	a.settingsOpen = true
}

// settingsDraft holds the values the settings modal can change, so closing it
// without saving restores them.
type settingsDraft struct {
	collectSaveDir string
	useMulticast   bool
	monitorQual    float64
	monitorFPS     float64
	roster         string
	bindAddr       string
	offlineTimeout int
	maxRateKBps    int
	mcastChunk     int
	broadcastFPS   int
	broadcastQual  int
}

// cancelSettings closes the settings modal and reverts unsaved edits.
func (a *App) cancelSettings() {
	a.autoCheckDraft = a.autoCheck
	a.fingerprintDraft = a.fingerprintEnabled
	snap := a.settingsSnapshot
	monitorChanged := snap.monitorQual != a.monitorQual || snap.monitorFPS != a.monitorFPS
	a.collectSaveDir = snap.collectSaveDir
	a.useMulticast = snap.useMulticast
	a.monitorQual = snap.monitorQual
	a.monitorFPS = snap.monitorFPS
	a.rosterInput = snap.roster
	a.bindAddr = snap.bindAddr
	a.offlineTimeout = snap.offlineTimeout
	a.maxRateKBps = snap.maxRateKBps
	a.mcastChunk = snap.mcastChunk
	a.broadcastFPS = snap.broadcastFPS
	a.broadcastQual = snap.broadcastQual
	a.settingsOpen = false
	a.syncRuntimeFlags()
	if monitorChanged && a.monitoring {
		a.sendMonitorConfig()
	}
}

// Settings modal navigation pages.
const (
	settingsTabClassroom = "课堂"
	settingsTabNetwork   = "网络"
	settingsTabMonitor   = "监控"
	settingsTabUpdates   = "更新"
	settingsTabAbout     = "关于"
)

// AppVersion is the teacher build version shown on the about page; the
// teacher binary overrides it with the version stamped at link time.
var AppVersion = "0.1.0"

var settingsTabs = []string{settingsTabClassroom, settingsTabNetwork, settingsTabMonitor, settingsTabUpdates, settingsTabAbout}

func (a *App) buildSettingsModal(c *ui.Context, pal theme.Palette) {
	if a.settingsTab == "" {
		a.settingsTab = settingsTabClassroom
	}
	ui.Column(c).Width(680).Height(560).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(4).Clip().Children(func() {
		ui.Row(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).Width(150).FillHeight().Background(pal.ChromeRail).Padding(12, 8).Gap(4).Children(func() {
				ui.Text(c, "设置").FontSize(15).Bold().Padding(4, 8)
				for _, id := range settingsTabs {
					id := id
					btn := ui.Button(c, id).Label("设置-"+id).FillWidth().Padding(7, 10).Radius(4).Justify(ui.Start)
					if a.settingsTab == id {
						btn.Background(pal.Selection).Border(1, pal.CardBorder)
					}
					if btn.Clicked() {
						a.settingsTab = id
					}
				}
			})
			ui.Column(c).Grow(1).FillHeight().Padding(16).Gap(10).Children(func() {
				switch a.settingsTab {
				case settingsTabNetwork:
					ui.Scroll(c).Grow(1).FillWidth().Gap(8).ScrollbarAxes(false, true).Scrollbars(true).Children(func() { a.buildSettingsNetworkPage(c, pal) })
				case settingsTabMonitor:
					a.buildSettingsMonitorPage(c, pal)
					ui.Spacer(c)
				case settingsTabUpdates:
					ui.Scroll(c).Grow(1).FillWidth().Gap(12).ScrollbarAxes(false, true).Scrollbars(true).Children(func() {
						ui.Text(c, "软件更新").FontSize(16).Bold()
						ui.Text(c, "教师端 · 当前版本 "+AppVersion).FontSize(12).TextColor(pal.TextMuted)
						a.updateChecker.View(c, &a.autoCheckDraft, &a.updateDraft, &a.updateProxyDraft)
					})
				case settingsTabAbout:
					ui.Scroll(c).Grow(1).FillWidth().Gap(8).ScrollbarAxes(false, true).Scrollbars(true).Children(func() { a.buildSettingsAboutPage(c, pal) })
				default:
					ui.Scroll(c).Grow(1).FillWidth().Gap(8).ScrollbarAxes(false, true).Scrollbars(true).Children(func() { a.buildSettingsClassroomPage(c, pal) })
				}
				ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
					if ui.Button(c, "取消").Clicked() {
						a.cancelSettings()
					}
					if ui.PrimaryButton(c, "保存并应用").Clicked() {
						a.applySettings()
					}
				})
			})
		})
	})
}

// applySettings commits the settings drafts and closes the modal.
func (a *App) applySettings() {
	prefix, err := a.updateDraft.Prefix()
	if err != nil {
		a.settingsTab = settingsTabUpdates
		return
	}
	proxy, err := updatepkg.NormalizeProxy(a.updateProxyDraft)
	if err != nil {
		a.settingsTab = settingsTabUpdates
		return
	}
	previousPrefix, previousProxy := a.updatePrefix, a.updateProxy
	a.updatePrefix = prefix
	a.updateProxy = proxy
	_ = updatepkg.SetProxy(proxy)
	previousAutoCheck := a.autoCheck
	a.autoCheck = a.autoCheckDraft
	previous := a.fingerprintEnabled
	a.fingerprintEnabled = a.fingerprintDraft
	a.settingsOpen = false
	a.syncRuntimeFlags()
	a.applyArchiveDir(a.collectSaveDir)
	if a.monitoring {
		a.sendMonitorConfig()
	}
	if draft := normalizeChannelID(a.channelInput); draft != a.channel {
		a.pendingChannel = draft
		a.statusNote = fmt.Sprintf("频道已改为 %s，重启教师端后生效（当前仍为 %s）", draft, a.channel)
	} else {
		a.pendingChannel = ""
		a.statusNote = "课堂设置已保存"
	}
	if err := a.savePersistedSettings(); err != nil {
		a.autoCheck = previousAutoCheck
		a.updatePrefix = previousPrefix
		a.updateProxy = previousProxy
		_ = updatepkg.SetProxy(previousProxy)
		a.fingerprintEnabled = previous
		a.statusNote = "设置保存失败：" + err.Error()
	} else if previous != a.fingerprintEnabled {
		a.statusNote = "设置已保存，身份指纹验证的修改将在重启教师端后生效"
	}
}

func (a *App) buildSettingsClassroomPage(c *ui.Context, pal theme.Palette) {
	ui.Text(c, "课堂设置").FontSize(16).Bold()
	ui.Text(c, "频道 ID (数字)").FontSize(12).TextColor(pal.TextMuted)
	// Edit a draft: the running transport and discovery beacon keep the
	// channel chosen at startup, so a change only applies after restart.
	ui.Select(c, &a.channelInput, numericChannelOptions())
	ui.Text(c, "频道修改后需重启教师端生效，学生端按频道 ID 自动加入。").FontSize(11).TextColor(pal.TextMuted)
	ui.Text(c, "默认作业存放目录").FontSize(12).TextColor(pal.TextMuted)
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.TextInput(c, &a.collectSaveDir).Placeholder("默认: 系统下载目录 (Downloads)").Grow(1)
		if ui.Button(c, "浏览...").Padding(4, 10).Clicked() {
			a.openCollectDirPicker()
		}
	})
	ui.Divider(c)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, "班级名单（当前激活班级："+a.classBook.Active+"）").FontSize(12).Bold()
		ui.Spacer(c)
		if ui.Button(c, "管理班级...").Padding(4, 10).Clicked() {
			// 先保存再切换：班级管理编辑的是同一份名单，直接关掉设置会把
			// 刚在文本框里改的名单留在内存里丢掉。
			a.applySettings()
			if !a.settingsOpen {
				a.openClassManager()
			}
		}
	})
	ui.Text(c, "一行一条：学号,姓名,班级（学号或班级可省略），也可导入 Excel（.xlsx，三列：学号、姓名、班级）。发起点名时下发学生端，学生在名单里选自己签到。").FontSize(11).TextColor(pal.TextMuted)
	ui.TextArea(c, &a.rosterInput).Placeholder("学号,姓名,班级（每行一名学生）").Height(90).FillWidth()
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		if ui.Button(c, "从文件导入...").Padding(4, 10).Clicked() {
			a.openRosterFilePicker()
		}
		if ui.Button(c, "下载 Excel 模板").Padding(4, 10).Clicked() {
			a.saveRosterTemplate()
		}
		if ui.Button(c, "清空").Padding(4, 10).Clicked() {
			a.rosterInput = ""
		}
		ui.Text(c, fmt.Sprintf("已识别 %d 人", len(core.ParseRoster(a.rosterInput)))).FontSize(11).TextColor(pal.TextMuted)
	})
}

// openRosterFilePicker loads a text/CSV/Excel roster into the settings draft.
func (a *App) openRosterFilePicker() {
	a.openRosterFilePickerInto(&a.rosterInput)
}

// openRosterFilePickerInto loads a roster file into the given text field.
func (a *App) openRosterFilePickerInto(target *string) {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Title:   "选择班级名单文件",
			Filters: []mygo.FileFilter{{Name: "名单文件 (Excel / 文本)", Extensions: []string{"xlsx", "xls", "txt", "csv"}}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		text, err := rosterFromFile(paths[0])
		if err != nil {
			a.runOnUI(func() { a.statusNote = "读取名单失败: " + err.Error() })
			return
		}
		a.runOnUI(func() {
			*target = text
			if n := len(core.ParseRoster(text)); n > 0 {
				a.statusNote = fmt.Sprintf("已从名单文件导入 %d 人", n)
			}
		})
	}()
}

// rosterFromFile reads a roster file: .xlsx worksheets are converted to the
// text format, .xls is refused (no BIFF parser), anything else is text. Text
// saved by Notepad on a Chinese Windows (GBK) and an Excel CSV's UTF-8 BOM
// are both accepted.
func rosterFromFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".xlsx":
		rows, err := core.ReadXLSX(data)
		if err != nil {
			return "", err
		}
		text := core.RosterText(core.RosterFromRows(rows))
		if text == "" {
			return "", errors.New("Excel 里没有读到学生名单，需要 学号、姓名、班级 三列")
		}
		return text, nil
	case ".xls":
		// shortcut: legacy BIFF .xls is not parsed; ask for a .xlsx save.
		return "", errors.New("旧版 .xls 请在 WPS/Excel 里另存为 .xlsx 后再导入")
	default:
		text := string(data)
		if !utf8.Valid(data) {
			decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(data)
			if err != nil {
				return "", errors.New("名单文件编码无法识别，请另存为 UTF-8 或 Excel（.xlsx）")
			}
			text = string(decoded)
		}
		return strings.TrimSpace(strings.TrimPrefix(text, "\ufeff")), nil
	}
}

// saveRosterTemplate writes the empty Excel roster template the teacher fills in.
func (a *App) saveRosterTemplate() {
	template := core.RosterTemplateXLSX()
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Title:       "保存班级名单模板",
			DefaultPath: "班级名单模板.xlsx",
			Filters:     []mygo.FileFilter{{Name: "Excel 工作簿", Extensions: []string{"xlsx"}}},
		})
		if err != nil || path == "" {
			return
		}
		note := "班级名单模板已保存: " + path
		if werr := os.WriteFile(path, template, 0o644); werr != nil {
			note = "保存模板失败: " + werr.Error()
		}
		a.runOnUI(func() { a.statusNote = note })
	}()
}

func (a *App) buildSettingsNetworkPage(c *ui.Context, pal theme.Palette) {
	ui.Text(c, "网络设置").FontSize(16).Bold()
	ui.Checkbox(c, &a.useMulticast, "优先使用 UDP 组播 + FEC 广播画面")
	ui.Text(c, "组播不可用时自动回退到 KCP 单播。").FontSize(11).TextColor(pal.TextMuted)
	ui.Divider(c)
	a.buildNetworkTuningSection(c, pal)
	ui.Divider(c)
	ui.Text(c, "学生端网络参数").FontSize(12).Bold()
	ui.Text(c, "向当前选中的学生端批量下发监听网卡模式，学生端保存后自动重连。").FontSize(11).TextColor(pal.TextMuted)
	if ui.Button(c, "批量设置学生端网络参数").Clicked() {
		a.settingsOpen = false
		a.networkModeInput = string(transport.NetworkModeMulti)
		a.networkInterfaceInput = ""
		a.networkIgnoreVirtual = true
		a.networkIgnoreVPN = true
		a.networkConfigOpen = true
	}
	ui.Divider(c)
	a.buildIdentitySection(c, pal)
}

// buildNetworkTuningSection follows 极域「网络」选项: bind NIC, offline tolerance,
// multicast rate cap / packet size, and broadcast frame rate / picture quality.
func (a *App) buildNetworkTuningSection(c *ui.Context, pal theme.Palette) {
	ui.Text(c, "传输与广播").FontSize(12).Bold()
	bindLabel := a.bindAddr
	if bindLabel == "" {
		bindLabel = "全部网卡"
	}
	bindOpts := append([]string{"全部网卡"}, localIPv4Options()...)
	if !slices.Contains(bindOpts, bindLabel) {
		bindOpts = append(bindOpts, bindLabel)
	}
	networkSelectRow(c, "绑定地址", &bindLabel, bindOpts, func(v string) {
		if v == "全部网卡" {
			a.bindAddr = ""
			return
		}
		a.bindAddr = v
	})
	ui.Text(c, "教师端只在该网卡地址上监听，修改后重启教师端生效。").FontSize(11).TextColor(pal.TextMuted)
	networkNumberRow(c, "网络许可时间（秒）", &a.offlineTimeout, []int{15, 30, 60, 120})
	ui.Text(c, "学生端超过该时长无响应才标记为离线。").FontSize(11).TextColor(pal.TextMuted)
	networkNumberRow(c, "最大传输速率（Kbps）", &a.maxRateKBps, []int{10240, 20480, 40960, 72000, 102400})
	ui.Text(c, "组播广播画面的发送限速，超过后等待发送而不是丢帧。").FontSize(11).TextColor(pal.TextMuted)
	networkNumberRow(c, "最大数据包大小（字节）", &a.mcastChunk, []int{1024, 1200, 1440, 2048})
	ui.Text(c, "组播广播每个 UDP 包携带的画面字节数，越小越抗丢包、开销越大。").FontSize(11).TextColor(pal.TextMuted)
	networkNumberRow(c, "屏幕广播帧速率（fps）", &a.broadcastFPS, []int{5, 10, 15, 20, 25, 30})
	qualLabel := "较好（85）"
	switch a.broadcastQual {
	case 60:
		qualLabel = "一般（60）"
	case 95:
		qualLabel = "最好（95）"
	}
	networkSelectRow(c, "屏幕广播图片质量", &qualLabel, []string{"一般（60）", "较好（85）", "最好（95）"}, func(v string) {
		switch v {
		case "一般（60）":
			a.broadcastQual = 60
		case "最好（95）":
			a.broadcastQual = 95
		default:
			a.broadcastQual = 85
		}
	})
}

func localIPv4Options() []string {
	var out []string
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			if ipnet, ok := addr.(*net.IPNet); ok {
				if ip4 := ipnet.IP.To4(); ip4 != nil && !ip4.IsLoopback() {
					out = append(out, ip4.String())
				}
			}
		}
	}
	return out
}

func networkSelectRow(c *ui.Context, label string, value *string, options []string, onChange func(string)) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, label).FontSize(12).Bold().Width(170)
		if ui.Select(c, value, options).Changed() {
			onChange(*value)
		}
	})
}

func networkNumberRow(c *ui.Context, label string, value *int, options []int) {
	opts := make([]string, len(options))
	for i, n := range options {
		opts[i] = strconv.Itoa(n)
	}
	cur := strconv.Itoa(*value)
	networkSelectRow(c, label, &cur, opts, func(v string) {
		if n, err := strconv.Atoi(v); err == nil {
			*value = n
		}
	})
}

func (a *App) buildSettingsMonitorPage(c *ui.Context, pal theme.Palette) {
	ui.Text(c, "监控设置").FontSize(16).Bold()
	ui.Row(c).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "监控画质").FontSize(12).Bold()
		ui.Spacer(c)
		ui.Text(c, fmt.Sprintf("%d%%", int(a.monitorQual))).FontSize(12).TextColor(pal.Accent)
	})
	if ui.Slider(c, &a.monitorQual, 30, 95).Label("监控画质滑块").Changed() && a.monitoring {
		a.sendMonitorConfig()
	}
	ui.Row(c).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "监控帧率").FontSize(12).Bold()
		ui.Spacer(c)
		ui.Text(c, fmt.Sprintf("%d FPS", int(a.monitorFPS))).FontSize(12).TextColor(pal.Accent)
	})
	if ui.Slider(c, &a.monitorFPS, 5, 30).Label("监控帧率滑块").Changed() && a.monitoring {
		a.sendMonitorConfig()
	}
	ui.Text(c, "监控进行中调整会立即下发到学生端。").FontSize(11).TextColor(pal.TextMuted)
}

func (a *App) buildSettingsAboutPage(c *ui.Context, pal theme.Palette) {
	ui.Text(c, "关于").FontSize(16).Bold()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Image(c, theme.IconMonitor).Size(40, 40)
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, "矩联电子教室 MatrixClass").FontSize(15).Bold()
			ui.Text(c, "教师端 · 版本 "+AppVersion).FontSize(12).TextColor(pal.TextMuted)
		})
		ui.Spacer(c)
		if ui.Button(c, "检查更新").FontSize(12).Padding(4, 10).Radius(4).Clicked() {
			a.settingsTab = settingsTabUpdates
		}
	})
	ui.Divider(c)
	aboutRow := func(key, val string) {
		ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
			ui.Text(c, key).FontSize(12).TextColor(pal.TextMuted).Width(80)
			ui.Text(c, val).FontSize(12).Grow(1)
		})
	}
	ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
		ui.Text(c, "开发者：").FontSize(12).TextColor(pal.TextMuted).Width(80)
		ui.Link(c, "JiuXia2025", "https://github.com/JiuXia2025").FontSize(12)
		ui.Text(c, "and").FontSize(12)
		ui.Link(c, "MatrixClassDev", "https://github.com/MatrixClass").FontSize(12)
	})
	aboutRow("支持平台", "Windows / Linux (x64, arm64, loong64) / macOS")
	linkRow := func(label, url string) {
		ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
			ui.Text(c, label).FontSize(12).TextColor(pal.TextMuted).Width(80)
			ui.Link(c, url, url).FontSize(12).Grow(1)
		})
	}
	linkRow("项目主页", "https://github.com/MatrixClass/MatrixClass")
	linkRow("使用文档", "https://matrix.nexrin.cc")
	if a.fingerprintEnabled && a.fingerprint != "" {
		aboutRow("身份指纹", a.fingerprint)
	}
	ui.Text(c, "局域网课堂管理：屏幕广播、屏幕监控、远程控制、文件分发、作业收取、随堂测验、网络影院、远程命令。").FontSize(11).TextColor(pal.TextMuted)
}

func (a *App) buildNetworkConfigModal(c *ui.Context, pal theme.Palette) {
	ui.Column(c).Width(500).Background(pal.Canvas).Border(1, pal.CardBorder).Radius(4).Padding(16).Gap(10).Children(func() {
		ui.Text(c, "批量设置学生端网络参数").FontSize(16).Bold()
		ui.Text(c, "当前选中的学生端将保存配置并自动重连。未选择设备时不会下发。").FontSize(12).TextColor(pal.TextMuted)
		ui.Text(c, "网络模式").FontSize(12).Bold()
		modeLabel := "多网卡（自动）"
		if a.networkModeInput == string(transport.NetworkModeSingle) {
			modeLabel = "单网卡（手动指定）"
		}
		if ui.Select(c, &modeLabel, []string{"多网卡（自动）", "单网卡（手动指定）"}).Changed() {
			if modeLabel == "单网卡（手动指定）" {
				a.networkModeInput = string(transport.NetworkModeSingle)
			} else {
				a.networkModeInput = string(transport.NetworkModeMulti)
			}
		}
		if a.networkModeInput == string(transport.NetworkModeSingle) {
			ui.TextInput(c, &a.networkInterfaceInput).Placeholder("网卡名称，例如 Ethernet 或 eth0").FillWidth()
		} else {
			ui.Checkbox(c, &a.networkIgnoreVirtual, "忽略虚拟机网卡")
			ui.Checkbox(c, &a.networkIgnoreVPN, "忽略 VPN 虚拟网卡")
		}
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Clicked() {
				a.networkConfigOpen = false
			}
			if ui.PrimaryButton(c, "下发到选中学生").Clicked() {
				targets := a.remoteTargetIDs()
				if len(targets) == 0 {
					a.statusNote = "请先在设备视图中选择要设置的学生机"
					return
				}
				cfg := transport.NetworkConfig{Mode: transport.NetworkMode(a.networkModeInput), InterfaceName: a.networkInterfaceInput, IgnoreVirtual: a.networkIgnoreVirtual, IgnoreVPN: a.networkIgnoreVPN}
				a.sendControlEnvelope(protocol.MsgStudentNetworkConfig, cfg, targets)
				a.networkConfigOpen = false
				a.statusNote = fmt.Sprintf("已向 %d 台学生机下发网络参数", len(targets))
			}
		})
	})
}

func (a *App) buildIdentitySection(c *ui.Context, pal theme.Palette) {
	ui.Checkbox(c, &a.fingerprintDraft, "启用教师端身份指纹验证")
	ui.Text(c, "保存后重启教师端生效。通信始终加密，学生端已有的绑定仍会校验。").FontSize(11).TextColor(pal.TextMuted)
	if !a.fingerprintDraft {
		ui.Text(c, "未绑定的新版学生端不会自动保存指纹，无法识别同频道的冒充者。").FontSize(11).TextColor(pal.TextMuted)
		return
	}
	ui.Text(c, "未绑定的学生端首次连接后会保存指纹。共享网络建议提前核对并填写指纹。").FontSize(11).TextColor(pal.TextMuted)
	if a.fingerprint == "" {
		ui.Text(c, "演示模式未启用身份认证。").FontSize(11).TextColor(pal.TextMuted)
		return
	}
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, a.fingerprint).FontSize(13).Bold().Grow(1)
		if ui.Button(c, "复制").Clicked() {
			if err := mygo.Clipboard.Write(transfer.TextData(a.fingerprint)); err != nil {
				a.statusNote = "复制失败: " + err.Error()
			} else {
				a.statusNote = "已复制教师端指纹"
			}
		}
	})
}
