package updates

import (
	"context"
	"os"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"nexlab/internal/updatepkg"
)

var publicKey string

func installer(role string, release Release) string {
	if publicKey == "" {
		return ""
	}
	platform := runtime.GOOS
	if platform == "windows" && LegacyWindows() {
		platform = "win7"
	}
	if platform == "linux" {
		if _, err := os.Stat("/etc/debian_version"); err == nil {
			platform = "deb"
		} else if _, err := os.Stat("/usr/bin/rpm"); err == nil {
			platform = "rpm"
		}
	}
	name := updatepkg.Filename(role, platform, runtime.GOARCH, release.Tag)
	if platform == "win7" && !release.hasAsset(name) {
		// A release published before the win7 target existed has no such
		// installer: leave Windows 7/8.1 to the download page.
		return ""
	}
	return name
}

// hasAsset reports whether the release lists the named asset. A release
// without an asset list (the redirect fallback) is taken to have it.
func (release Release) hasAsset(name string) bool {
	if len(release.Assets) == 0 {
		return true
	}
	for _, asset := range release.Assets {
		if asset.Name == name {
			return true
		}
	}
	return false
}

func (checker *Checker) Attach(ctx context.Context, parent *mygo.Window, role, version, prefix string, automatic bool, refresh func()) {
	var active *updateWindow
	ctx, cancelParent := context.WithCancel(ctx)
	parent.OnClosed(cancelParent)
	checker.mu.Lock()
	checker.startupSource = NewSource(prefix)
	checker.history = readHistory(role)
	checker.notify = func(release Release) {
		parent.Update(func() {
			if ctx.Err() != nil {
				return
			}
			if active != nil {
				active.win.Focus()
				return
			}
			session, cancel := context.WithCancel(ctx)
			name := installer(role, release)
			status := ""
			if name == "" && publicKey != "" && LegacyWindows() {
				status = "当前版本暂未提供 Windows 7 / 8.1 安装包，请前往官网下载。"
			}
			panel := &updateWindow{ctx: session, checker: checker, role: role, version: version, release: release, name: name, status: status, source: NewSource(release.prefix)}
			active = panel
			panel.win = mygo.NewWindow(mygo.WindowOptions{Title: "MatrixClass 软件更新", Width: 560, Height: 490, MinWidth: 500, MinHeight: 420, AlwaysOnTop: role == "student", Content: ui.View(panel.view)})
			stop := context.AfterFunc(ctx, func() { panel.win.Destroy() })
			panel.win.OnClosed(func() { stop(); cancel(); active = nil })
		})
	}
	checker.mu.Unlock()
	checker.Start(ctx, version, automatic, refresh)
}

func downloadLinks(c *ui.Context) {
	ui.Link(c, "前往官网下载", downloadPage).FontSize(12)
	ui.Link(c, "备用入口", downloadHTML).FontSize(12)
}

func (checker *Checker) View(c *ui.Context, automatic *bool, source *Source) {
	ui.Divider(c)
	if automatic != nil {
		ui.Checkbox(c, automatic, "启动时自动检查更新")
	}
	checker.mu.Lock()
	busy, cancel, status, failed, history := checker.busy, checker.cancelDownload, checker.status, checker.failed, checker.history
	checker.mu.Unlock()
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "更新源").FontSize(12)
		if ui.Select(c, &source.mode, sourceOptions(true)).Width(185).Disabled(busy).Changed() {
			checker.clearStatus()
		}
		ui.Spacer(c)
		if cancel != nil {
			if ui.Button(c, "取消下载").Clicked() {
				cancel()
			}
		} else if ui.Button(c, "检查更新").Disabled(busy).Clicked() {
			checker.run(true, *source)
		}
	})
	if source.mode == custom {
		if ui.TextInput(c, &source.address).FillWidth().Placeholder("HTTPS 镜像前缀，如 https://mirror.example.org/").ReadOnly(busy).Changed() {
			checker.clearStatus()
		}
	}
	ui.Row(c).FillWidth().Gap(8).Children(func() {
		if _, err := source.Prefix(); err != nil {
			status = err.Error()
		}
		ui.Text(c, status).FontSize(12).Grow(1)
		if failed {
			downloadLinks(c)
		} else {
			ui.Link(c, "版本发布页", releasePage).FontSize(12)
		}
	})
	if len(history) > 0 {
		ui.Divider(c)
		ui.Text(c, "最近更新记录").FontSize(13).Bold()
		for _, line := range history {
			ui.Text(c, line).FontSize(12)
		}
	}
}
