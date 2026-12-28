package student

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"nexlab/internal/exitpass"
	"nexlab/internal/transport"
	"nexlab/internal/ui/theme"
	"nexlab/internal/ui/winfit"
	"nexlab/internal/updatepkg"
	"nexlab/internal/updates"
)

func (a *App) loadNetworkConfig() {
	if a.networkConfigPath != "" {
		if data, err := os.ReadFile(a.networkConfigPath); err == nil {
			_ = json.Unmarshal(data, &a.networkConfig)
		}
	}
	a.networkMode = networkModeLabel(a.networkConfig.Mode)
	a.teacherIP = a.networkConfig.TeacherIP
	a.networkInterface = a.networkConfig.InterfaceName
	a.ignoreVirtual = a.networkConfig.IgnoreVirtual
	a.ignoreVPN = a.networkConfig.IgnoreVPN
}

func (a *App) NetworkConfig() transport.NetworkConfig { return a.networkConfig }

func (a *App) ApplyNetworkConfig(cfg transport.NetworkConfig) error {
	if cfg.TeacherIP != "" {
		ip := net.ParseIP(cfg.TeacherIP)
		if ip.To4() == nil || !ip.IsGlobalUnicast() {
			return errors.New("请填写有效的教师机局域网 IPv4 地址，或留空自动发现")
		}
	}
	if cfg.Mode != transport.NetworkModeSingle && cfg.Mode != transport.NetworkModeMulti {
		cfg.Mode = transport.NetworkModeMulti
	}
	if cfg.Mode == transport.NetworkModeSingle && cfg.InterfaceName == "" {
		return errors.New("单网卡模式必须选择网卡")
	}
	if a.networkConfigPath != "" {
		if err := os.MkdirAll(filepath.Dir(a.networkConfigPath), 0o755); err != nil {
			return err
		}
		data, err := json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(a.networkConfigPath, append(data, '\n'), 0o600); err != nil {
			return err
		}
	}
	a.networkConfig = cfg
	a.teacherIP = cfg.TeacherIP
	a.networkMode = networkModeLabel(cfg.Mode)
	a.networkInterface = cfg.InterfaceName
	a.ignoreVirtual = cfg.IgnoreVirtual
	a.ignoreVPN = cfg.IgnoreVPN
	if a.onNetworkConfig != nil {
		a.onNetworkConfig(cfg)
	}
	a.statusNote = "网络参数已保存，正在重新连接"
	return nil
}

func localInterfaceOptions() []string {
	ifaces, _ := net.Interfaces()
	options := []string{""}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp != 0 && iface.Flags&net.FlagLoopback == 0 {
			options = append(options, iface.Name)
		}
	}
	return options
}

func networkModeOptions() []string {
	return []string{"多网卡（自动）", "单网卡（手动选择）"}
}

func networkModeLabel(mode transport.NetworkMode) string {
	if mode == transport.NetworkModeSingle {
		return "单网卡（手动选择）"
	}
	return "多网卡（自动）"
}

func networkModeValue(label string) transport.NetworkMode {
	if label == "单网卡（手动选择）" {
		return transport.NetworkModeSingle
	}
	return transport.NetworkModeMulti
}

const (
	passwordModeSetup    = "setup"
	passwordModeExit     = "exit"
	passwordModeSettings = "settings-auth"
)

func (a *App) loadExitPasswordHash() string {
	if a.exitPasswordStore == nil {
		return ""
	}
	hash, _, err := a.exitPasswordStore.Load()
	if err != nil {
		return ""
	}
	return hash
}

// verifyExitPassword checks raw against the stored hash. A successful match
// against a legacy unsalted SHA-256 value upgrades it to a salted hash on a
// best-effort basis.
// setExitPasswordError stores the message and repaints the password window;
// without the repaint a wrong password looked like a dead button.
func (a *App) setExitPasswordError(msg string) {
	a.mu.Lock()
	a.exitPasswordError = msg
	w := a.exitPasswordWin
	a.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

func (a *App) verifyExitPassword(raw string) bool {
	a.mu.Lock()
	stored := a.exitPasswordHash
	a.mu.Unlock()
	ok, legacy := exitpass.Verify(stored, raw)
	if ok && legacy && a.exitPasswordStore != nil {
		if newHash, upgraded := a.exitPasswordStore.UpgradeLegacy(raw); upgraded {
			a.mu.Lock()
			a.exitPasswordHash = newHash
			a.mu.Unlock()
		}
	}
	return ok
}

func (a *App) loadChannel() string {
	if a.channelPath == "" {
		return ""
	}
	b, err := os.ReadFile(a.channelPath)
	if err != nil {
		return ""
	}
	channel := strings.TrimSpace(string(b))
	if channel == "" {
		return ""
	}
	for _, r := range channel {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return strings.TrimLeft(channel, "0")
}

func (a *App) saveChannel(raw string) error {
	channel := strings.TrimLeft(strings.TrimSpace(raw), "0")
	if channel == "" {
		return errors.New("频道 ID 必须是正整数")
	}
	for _, r := range channel {
		if r < '0' || r > '9' {
			return errors.New("频道 ID 必须是数字")
		}
	}
	if a.channelPath != "" {
		if err := os.MkdirAll(filepath.Dir(a.channelPath), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(a.channelPath, []byte(channel+"\n"), 0o600); err != nil {
			return err
		}
	}
	a.mu.Lock()
	a.channel = channel
	a.mu.Unlock()
	return nil
}

// saveSetupTeacherIP stores the optional teacher address typed on the first run
// dialog. Leaving it blank keeps auto-discovery, and it only reports changed
// when the value really differs so first runs still connect exactly once.
func (a *App) saveSetupTeacherIP() (bool, error) {
	a.mu.Lock()
	ip := strings.TrimSpace(a.teacherIP)
	cfg := a.networkConfig
	a.mu.Unlock()
	if ip == cfg.TeacherIP {
		return false, nil
	}
	cfg.TeacherIP = ip
	if err := a.ApplyNetworkConfig(cfg); err != nil {
		return false, err
	}
	return true, nil
}

func (a *App) InitialSetupRequired() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.passwordMode == passwordModeSetup
}

func (a *App) Channel() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.channel
}

func (a *App) saveExitPassword(raw string) error {
	if a.exitPasswordStore == nil {
		return errors.New("未配置退出密码存储位置")
	}
	primary, legacy := a.exitPasswordStore.Paths()
	if primary == "" && legacy == "" {
		// In-memory only (tests and embedded demo mode).
		hash, err := exitpass.HashPassword(raw)
		if err != nil {
			return err
		}
		a.mu.Lock()
		a.exitPasswordHash = hash
		a.mu.Unlock()
		return nil
	}
	if err := a.exitPasswordStore.SavePassword(raw); err != nil {
		return err
	}
	hash, _, err := a.exitPasswordStore.Load()
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.exitPasswordHash = hash
	a.mu.Unlock()
	return nil
}

// SetExitPassword replaces the stored password with one the teacher pushed,
// so machines set up with different passwords can be unified remotely.
func (a *App) SetExitPassword(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return errors.New("密码不能为空")
	}
	return a.saveExitPassword(raw)
}

func (a *App) clearExitPassword() {
	a.mu.Lock()
	a.exitPasswordHash = ""
	a.mu.Unlock()
	if a.exitPasswordStore != nil {
		_ = a.exitPasswordStore.Clear()
	}
}

func (a *App) EnsureExitPasswordConfigured() {
	if a.InitialSetupRequired() {
		a.showExitPasswordWindow(true)
	}
}

// ExitAuthorized reports whether the exit password was accepted.
func (a *App) ExitAuthorized() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.exitAuthorized
}

// ExitPasswordConfigured reports whether a password exists for operations
// that must authenticate outside the normal student window, such as uninstall.
func (a *App) ExitPasswordConfigured() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.exitPasswordHash != ""
}

func (a *App) RequestExit() {
	a.mu.Lock()
	configured := a.exitPasswordHash != ""
	a.mu.Unlock()
	if !configured {
		a.showPasswordWindow(passwordModeSetup)
		return
	}
	a.showPasswordWindow(passwordModeExit)
}

func (a *App) OpenParameterSettings() {
	a.mu.Lock()
	configured := a.exitPasswordHash != ""
	a.mu.Unlock()
	if !configured {
		a.showPasswordWindow(passwordModeSetup)
		return
	}
	a.showPasswordWindow(passwordModeSettings)
}

func (a *App) showExitPasswordWindow(setup bool) {
	if setup {
		a.showPasswordWindow(passwordModeSetup)
		return
	}
	a.showPasswordWindow(passwordModeExit)
}

func passwordWindowTitle(mode string) string {
	switch mode {
	case passwordModeSetup:
		return "学生端首次设置"
	case passwordModeSettings:
		return "学生端参数设置验证"
	default:
		return "退出学生端"
	}
}

func (a *App) showPasswordWindow(mode string) {
	setup := mode == passwordModeSetup
	a.mu.Lock()
	mainWin := a.win
	w := a.exitPasswordWin
	a.exitPasswordSetup = setup
	a.passwordMode = mode
	a.exitPasswordInput = ""
	a.exitPasswordConfirm = ""
	a.exitPasswordError = ""
	a.mu.Unlock()
	if mainWin == nil {
		return
	}
	mainWin.Update(func() {
		windowHeight := 280
		minWindowHeight := 250
		if setup {
			windowHeight = 420
			minWindowHeight = 380
		}
		if w == nil {
			w = mygo.NewWindow(winfit.Apply(mygo.WindowOptions{
				Title:       passwordWindowTitle(mode),
				Width:       420,
				Height:      windowHeight,
				MinWidth:    380,
				MinHeight:   minWindowHeight,
				AlwaysOnTop: true,
				Frameless:   false,
				Content:     ui.View(a.ExitPasswordView),
			}))
			w.SetClosable(false)
			w.OnClosed(func() {
				a.mu.Lock()
				if a.exitPasswordWin == w {
					a.exitPasswordWin = nil
				}
				a.mu.Unlock()
			})
			a.mu.Lock()
			a.exitPasswordWin = w
			a.mu.Unlock()
		} else {
			w.SetTitle(passwordWindowTitle(mode))
			w.SetMinimumSize(380, minWindowHeight)
			w.SetSize(420, windowHeight)
		}
		w.SetAlwaysOnTop(true)
		w.Show()
		w.Focus()
		w.Invalidate()
	})
}

func (a *App) ExitPasswordView(c *ui.Context) {
	a.mu.Lock()
	setup := a.exitPasswordSetup
	mode := a.passwordMode
	errText := a.exitPasswordError
	a.mu.Unlock()
	showErr := func() {
		if errText != "" {
			ui.Text(c, errText).FontSize(12).TextColor(ui.Hex("#B42318"))
		}
	}
	ui.Column(c).Fill().Padding(20).Gap(12).Background(theme.GetPalette(false).Canvas).Children(func() {
		if setup {
			ui.Text(c, "首次启动：设置学生端参数").FontSize(17).Bold()
			ui.Text(c, "设置频道 ID 和学生端退出密码后才会连接教师端。").FontSize(12).TextColor(theme.GetPalette(false).TextMuted)
			ui.TextInput(c, &a.channelInput).Placeholder("频道 ID（仅数字）").FillWidth().AutoFocus()
			ui.TextInput(c, &a.teacherIP).Placeholder("教师机 IP（可选，留空自动发现）").FillWidth()
			ui.TextInput(c, &a.exitPasswordInput).Password().Placeholder("设置退出密码").FillWidth()
			ui.TextInput(c, &a.exitPasswordConfirm).Password().Placeholder("再次输入退出密码").FillWidth()
			if a.trust != nil {
				ui.TextInput(c, &a.trustInput).Placeholder("教师端指纹（可选，留空时按教师端设置决定是否绑定）").FillWidth()
			}
			showErr()
			if ui.PrimaryButton(c, "保存并连接").Clicked() {
				if strings.TrimSpace(a.exitPasswordInput) == "" || a.exitPasswordInput != a.exitPasswordConfirm {
					a.setExitPasswordError("两次输入的密码不一致或为空")
				} else if err := a.saveTrustedFingerprint(a.trustInput); err != nil {
					a.setExitPasswordError(err.Error())
				} else if err := a.saveChannel(a.channelInput); err != nil {
					a.setExitPasswordError(err.Error())
				} else if changed, err := a.saveSetupTeacherIP(); err != nil {
					a.setExitPasswordError(err.Error())
				} else if err := a.saveExitPassword(a.exitPasswordInput); err != nil {
					a.setExitPasswordError("保存失败: " + err.Error())
				} else {
					a.passwordMode = passwordModeExit
					// 改过教师机 IP 时 ApplyNetworkConfig 已经触发重连，别再连一次。
					if !changed && a.onSetupComplete != nil {
						a.onSetupComplete(a.channel)
					}
					a.closeExitPasswordWindow()
				}
			}
		} else if mode == passwordModeSettings {
			ui.Text(c, "参数设置需要密码").FontSize(17).Bold()
			ui.Text(c, "请输入学生端密码后进入参数设置。").FontSize(12).TextColor(theme.GetPalette(false).TextMuted)
			ui.TextInput(c, &a.exitPasswordInput).Password().Placeholder("学生端密码").FillWidth().AutoFocus()
			showErr()
			if ui.PrimaryButton(c, "验证并继续").Clicked() {
				if !a.verifyExitPassword(a.exitPasswordInput) {
					a.setExitPasswordError("密码错误")
				} else {
					a.mu.Lock()
					a.passwordMode = passwordModeExit
					a.mu.Unlock()
					a.closeExitPasswordWindow()
					a.showSettingsWindow()
				}
			}
			if ui.Button(c, "取消").Clicked() {
				a.mu.Lock()
				a.passwordMode = passwordModeExit
				a.mu.Unlock()
				a.closeExitPasswordWindow()
			}
		} else {
			ui.Text(c, "退出学生端").FontSize(17).Bold()
			ui.Text(c, "请输入学生端密码后关闭学生端。").FontSize(12).TextColor(theme.GetPalette(false).TextMuted)
			ui.TextInput(c, &a.exitPasswordInput).Password().Placeholder("学生端密码").FillWidth().AutoFocus()
			showErr()
			if ui.PrimaryButton(c, "确认退出").Clicked() {
				if !a.verifyExitPassword(a.exitPasswordInput) {
					a.setExitPasswordError("密码错误")
				} else {
					a.mu.Lock()
					a.exitAuthorized = true
					a.mu.Unlock()
					a.closeExitPasswordWindow()
					mygo.App.Quit()
				}
			}
			if ui.Button(c, "取消").Clicked() {
				a.closeExitPasswordWindow()
			}
		}
	})
}

func (a *App) loadUpdateSource() {
	if dataDir := a.updateSourceDir(); dataDir != "" {
		if data, err := os.ReadFile(filepath.Join(dataDir, "student-update-source")); err == nil {
			a.updatePrefix = strings.TrimSpace(string(data))
		}
		if data, err := os.ReadFile(filepath.Join(dataDir, "student-update-proxy")); err == nil {
			a.updateProxy = strings.TrimSpace(string(data))
		}
	}
	_ = updatepkg.SetProxy(a.updateProxy)
	a.updateDraft = updates.NewSource(a.updatePrefix)
	a.updateProxyDraft = a.updateProxy
}

func (a *App) updateSourceDir() string {
	if a.exitPasswordPath == "" {
		return ""
	}
	return filepath.Dir(a.exitPasswordPath)
}

func (a *App) saveUpdateSource() error {
	prefix, err := a.updateDraft.Prefix()
	if err != nil {
		return err
	}
	proxy, err := updatepkg.NormalizeProxy(a.updateProxyDraft)
	if err != nil {
		return err
	}
	dir := a.updateSourceDir()
	if dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		for name, value := range map[string]string{"student-update-source": prefix, "student-update-proxy": proxy} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
				return err
			}
		}
	}
	a.updatePrefix = prefix
	a.updateProxy = proxy
	_ = updatepkg.SetProxy(proxy)
	return nil
}

// deviceNamePath is the settings override of the device name; absent means
// the hostname is used.
func (a *App) deviceNamePath() string {
	if a.exitPasswordPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.exitPasswordPath), "student-device-name")
}

func (a *App) loadDeviceName() {
	path := a.deviceNamePath()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if name := strings.TrimSpace(string(data)); name != "" {
		a.machineName = name
	}
}

// saveDeviceName persists the device name; the hostname clears the override.
func (a *App) saveDeviceName(raw string) error {
	name := strings.TrimSpace(raw)
	if name == a.hostName {
		name = ""
	}
	if path := a.deviceNamePath(); path != "" {
		if name == "" {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		} else {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
				return err
			}
		}
	}
	if name == "" {
		a.machineName = a.hostName
	} else {
		a.machineName = name
	}
	return nil
}

// SetDeviceName applies a device name pushed by the teacher and persists it.
func (a *App) SetDeviceName(raw string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.saveDeviceName(raw); err != nil {
		return err
	}
	a.deviceNameInput = a.machineName
	return nil
}

// MachineName is the device name the teacher sees; it is registered on connect.
func (a *App) MachineName() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.machineName
}

func (a *App) showSettingsWindow() {
	a.mu.Lock()
	a.updateDraft = updates.NewSource(a.updatePrefix)
	a.updateProxyDraft = a.updateProxy
	mainWin := a.win
	a.channelInput = a.channel
	a.deviceNameInput = a.machineName
	a.teacherIP = a.networkConfig.TeacherIP
	a.networkMode = networkModeLabel(a.networkConfig.Mode)
	a.networkInterface = a.networkConfig.InterfaceName
	a.ignoreVirtual = a.networkConfig.IgnoreVirtual
	a.ignoreVPN = a.networkConfig.IgnoreVPN
	a.settingsError = ""
	if a.trust != nil {
		a.trustInput = a.trust.Pinned()
	}
	a.initialTrustInput = a.trustInput
	w := a.settingsWin
	a.mu.Unlock()
	if mainWin == nil {
		return
	}
	mainWin.Update(func() {
		if w != nil && w.IsVisible() {
			w.Focus()
			return
		}
		if w == nil {
			w = mygo.NewWindow(winfit.Apply(mygo.WindowOptions{Title: "学生端参数设置", Width: 480, Height: 540, MinWidth: 420, MinHeight: 480, AlwaysOnTop: true, Frameless: false, Content: ui.View(a.SettingsView)}))
			w.OnClosed(func() {
				a.mu.Lock()
				if a.settingsWin == w {
					a.settingsWin = nil
				}
				a.mu.Unlock()
			})
			a.mu.Lock()
			a.settingsWin = w
			a.mu.Unlock()
		}
		if ctx, ok := a.lifecycleContext(); ok {
			session, cancel := context.WithCancel(ctx)
			var offHide, offClose func()
			stop := func() {
				cancel()
				offHide()
				offClose()
			}
			offHide = w.OnHide(stop)
			offClose = w.OnClosed(stop)
			a.updateChecker = &updates.Checker{}
			a.updateChecker.Attach(session, w, "student", a.updateVersion, a.updatePrefix, false, w.Invalidate)
		}
		w.SetAlwaysOnTop(true)
		w.Show()
		w.Focus()
		w.Invalidate()
	})
}

func (a *App) SettingsView(c *ui.Context) {
	a.mu.Lock()
	errText := a.settingsError
	a.mu.Unlock()
	ui.Column(c).Fill().Padding(20).Gap(12).Background(theme.GetPalette(false).Canvas).Children(func() {
		ui.Text(c, "学生端参数设置").FontSize(17).Bold()
		ui.Scroll(c).Grow(1).FillWidth().Gap(10).ScrollbarAxes(false, true).Scrollbars(true).Children(func() {
			ui.Text(c, "设备名称").FontSize(12).Bold()
			ui.TextInput(c, &a.deviceNameInput).Placeholder("默认：" + a.hostName).FillWidth()
			ui.Text(c, "教师端设备列表显示此名称，留空使用主机名。").FontSize(11).TextColor(theme.GetPalette(false).TextMuted)
			ui.Text(c, "修改频道后将按新频道重新连接。").FontSize(12).TextColor(theme.GetPalette(false).TextMuted)
			ui.TextInput(c, &a.channelInput).Placeholder("频道 ID（仅数字）").FillWidth().AutoFocus()
			ui.Text(c, "教师机 IPv4 地址（可选，留空自动发现）").FontSize(12).Bold()
			ui.TextInput(c, &a.teacherIP).Placeholder("例如 192.168.1.10").FillWidth()
			ui.Text(c, "网络连接模式").FontSize(12).Bold()
			if ui.Select(c, &a.networkMode, networkModeOptions()).Changed() {
				a.Invalidate()
			}
			if networkModeValue(a.networkMode) == transport.NetworkModeSingle {
				ui.Text(c, "手动选择监听网卡").FontSize(12).TextColor(theme.GetPalette(false).TextMuted)
				ui.Select(c, &a.networkInterface, localInterfaceOptions())
			} else {
				ui.Checkbox(c, &a.ignoreVirtual, "忽略虚拟机网卡")
				ui.Checkbox(c, &a.ignoreVPN, "忽略 VPN 虚拟网卡")
			}
			if a.trust != nil {
				ui.Text(c, "信任的教师端指纹").FontSize(12).Bold()
				ui.TextInput(c, &a.trustInput).Placeholder("留空则信任下一次连接的教师端").FillWidth()
				ui.Text(c, "只接受此指纹的教师端控制本机。更换教师机密钥后需在此清空或更新。").FontSize(11).TextColor(theme.GetPalette(false).TextMuted)
			}
			ui.Text(c, "学生端 · 版本 "+a.updateVersion).FontSize(12).Bold()
			a.updateChecker.View(c, nil, &a.updateDraft, &a.updateProxyDraft)
		})
		cfg := transport.NetworkConfig{TeacherIP: strings.TrimSpace(a.teacherIP), Mode: networkModeValue(a.networkMode), InterfaceName: a.networkInterface, IgnoreVirtual: a.ignoreVirtual, IgnoreVPN: a.ignoreVPN}
		deviceName := strings.TrimSpace(a.deviceNameInput)
		if deviceName == "" {
			deviceName = a.hostName
		}
		reconnect := strings.TrimSpace(a.channelInput) != a.channel || cfg != a.networkConfig || strings.TrimSpace(a.trustInput) != a.initialTrustInput || deviceName != a.machineName
		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Clicked() {
				if a.settingsWin != nil {
					a.settingsWin.Hide()
				}
			}
			label := "保存"
			if reconnect {
				label = "保存并重连"
			}
			if ui.PrimaryButton(c, label).Clicked() {
				if err := a.saveUpdateSource(); err != nil {
					a.settingsError = err.Error()
				} else if err := a.saveDeviceName(a.deviceNameInput); err != nil {
					a.settingsError = err.Error()
				} else if !reconnect {
					if a.settingsWin != nil {
						a.settingsWin.Hide()
					}
				} else if err := a.saveTrustedFingerprint(a.trustInput); err != nil {
					a.settingsError = err.Error()
				} else if err := a.saveChannel(a.channelInput); err != nil {
					a.settingsError = err.Error()
				} else if err := a.ApplyNetworkConfig(cfg); err != nil {
					a.settingsError = err.Error()
				} else {
					a.statusNote = "正在切换频道 ID: " + a.channel
					if a.onNetworkConfig == nil && a.onSetupComplete != nil {
						a.onSetupComplete(a.channel)
					}
					if a.settingsWin != nil {
						a.settingsWin.Hide()
					}
				}
			}
		})
		if errText != "" {
			ui.Text(c, errText).FontSize(12).TextColor(ui.Hex("#B42318"))
		}
	})
}

func (a *App) closeExitPasswordWindow() {
	a.mu.Lock()
	w := a.exitPasswordWin
	a.exitPasswordWin = nil
	a.mu.Unlock()
	if w != nil {
		w.Hide()
	}
}

func (a *App) ResetExitPassword() {
	a.clearExitPassword()
	a.showExitPasswordWindow(true)
}

// saveTrustedFingerprint pins the teacher fingerprint; empty clears the pin
// so the next authenticated teacher is trusted on first use.
func (a *App) saveTrustedFingerprint(raw string) error {
	if a.trust == nil {
		return nil
	}
	if strings.TrimSpace(raw) == a.trust.Pinned() {
		return nil
	}
	if err := a.trust.SetPinned(raw); err != nil {
		if errors.Is(err, transport.ErrInvalidFingerprnt) {
			return errors.New("教师端指纹格式不正确，应为 32 位十六进制字符")
		}
		return err
	}
	a.trustInput = a.trust.Pinned()
	return nil
}
