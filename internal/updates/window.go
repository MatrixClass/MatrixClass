package updates

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"nexlab/internal/updatepkg"
)

type updateWindow struct {
	ctx                         context.Context
	win                         *mygo.Window
	checker                     *Checker
	release                     Release
	role, version, name, status string
	source                      Source
	running, failed             bool
	installing                  bool
	cancel                      context.CancelFunc
	progress                    updatepkg.Progress
	pkg                         updatepkg.Package
}

func (release Release) bases() []string {
	urls := []string{release.downloadBase()}
	if release.prefix == "" || NewSource(release.prefix).mode == custom {
		return urls
	}
	for _, prefix := range append([]string{""}, mirrors...) {
		if prefix != "" {
			prefix = "https://" + prefix + "/"
		}
		if prefix != release.prefix {
			urls = append(urls, prefix+releasePage+"/download/"+release.Tag)
		}
	}
	return urls
}

func (panel *updateWindow) view(c *ui.Context) {
	ui.Column(c).Fill().Padding(18).Gap(10).Children(func() {
		ui.Text(c, "发现新版本 "+panel.release.Tag).FontSize(18).Bold()
		ui.Row(c).FillWidth().Children(func() {
			ui.Text(c, "当前版本 "+panel.version).FontSize(12)
			ui.Spacer(c)
			ui.Link(c, "版本发布页", releasePage+"/tag/"+panel.release.Tag).FontSize(12)
		})
		ui.Divider(c)
		ui.Scroll(c).Grow(1).FillWidth().ScrollbarAxes(false, true).Scrollbars(true).Gap(5).Children(func() {
			notes := strings.TrimSpace(panel.release.Notes)
			if notes == "" {
				notes = "暂无更新说明。"
			}
			for _, line := range strings.Split(notes, "\n") {
				ui.Text(c, strings.TrimSpace(line)).FillWidth().FontSize(13)
			}
		})
		ui.Divider(c)
		if panel.running {
			state := panel.progress
			if state.Total > 0 {
				ui.Progress(c, float64(state.Done)/float64(state.Total)).FillWidth().Height(6)
				remaining := "计算中"
				if state.Speed > 0 {
					remaining = (time.Duration(float64(state.Total-state.Done)/state.Speed) * time.Second).String()
				}
				ui.Text(c, fmt.Sprintf("%.1f / %.1f MiB   ·   %.2f MiB/s   ·   剩余 %s", float64(state.Done)/(1<<20), float64(state.Total)/(1<<20), state.Speed/(1<<20), remaining)).FontSize(12)
			}
		} else if panel.pkg.Path == "" && panel.name != "" {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "下载源")
				ui.Select(c, &panel.source.mode, sourceOptions(panel.source.address != "")).Width(200)
			})
			if panel.source.mode == custom {
				ui.Text(c, panel.source.address).FontSize(12)
			} else if panel.source.mode != direct {
				ui.Text(c, "镜像失败时将尝试 GitHub 和其他预置镜像。").FontSize(12)
			}
		}
		if panel.status != "" {
			ui.Text(c, panel.status).FillWidth().FontSize(12)
		}
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			if panel.failed || panel.name == "" {
				downloadLinks(c)
			}
			ui.Spacer(c)
			switch {
			case panel.running:
				if ui.Button(c, "取消下载").Clicked() {
					panel.cancel()
				}
			case panel.pkg.Path != "":
				if ui.Button(c, "所在目录").Clicked() {
					mygo.Shell.ShowItemInFolder(panel.pkg.Path)
				}
				if ui.PrimaryButton(c, "打开安装程序").Disabled(panel.installing).Clicked() {
					panel.install()
				}
			default:
				if ui.Button(c, "稍后再说").Clicked() {
					panel.win.Destroy()
				}
				if panel.name != "" && ui.PrimaryButton(c, "下载并验证安装包").Clicked() {
					panel.start()
				}
			}
		})
	})
}

func (panel *updateWindow) start() {
	prefix, err := panel.source.Prefix()
	if err != nil || panel.ctx.Err() != nil {
		return
	}
	panel.release.prefix = prefix
	transfer, cancel := context.WithTimeout(panel.ctx, 30*time.Minute)
	checker := panel.checker
	checker.mu.Lock()
	if checker.busy {
		checker.mu.Unlock()
		cancel()
		return
	}
	checker.busy, checker.cancelDownload, checker.failed = true, cancel, false
	checker.mu.Unlock()
	panel.running, panel.failed, panel.cancel = true, false, cancel
	panel.status = "选择安装包保存目录"
	panel.progress = updatepkg.Progress{}
	job := updatepkg.Transfer{Bases: panel.release.bases(), Name: panel.name, Tag: panel.release.Tag, Public: publicKey}
	go func() {
		defer cancel()
		dirs, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: panel.win, Title: "选择安装包保存目录", Directory: true, CreateDirectories: true})
		var pkg updatepkg.Package
		if len(dirs) == 1 && err == nil && transfer.Err() == nil {
			job.Dir = dirs[0]
			if cache, cacheErr := os.UserCacheDir(); cacheErr == nil {
				job.Cache = filepath.Join(cache, "MatrixClass", "updates", panel.role)
			}
			job.Progress = func(state updatepkg.Progress) {
				message := fmt.Sprintf("正在验证更新清单 · 来源 %d/%d", state.Attempt, len(job.Bases))
				if state.Total > 0 {
					message = fmt.Sprintf("下载 %d%% · 已复用 %.1f MiB · 来源 %d/%d", state.Done*100/state.Total, float64(state.Reused)/(1<<20), state.Attempt, len(job.Bases))
				}
				panel.win.Update(func() {
					if panel.ctx.Err() == nil {
						panel.progress = state
						panel.status = message
					}
				})
				checker.setStatus(message, false)
			}
			pkg, err = job.Run(transfer)
		}
		message, failed := "安装包已验证，请保存工作后再安装。", false
		switch {
		case pkg.Path != "":
			if runtime.GOOS == "darwin" {
				message = "打开 DMG 后，将应用拖入「应用程序」并确认替换。"
			}
			checker.record(panel.role, job.Tag, "已验证安装包")
		case transfer.Err() == context.Canceled || err == nil:
			message = "已取消下载"
		default:
			message, failed = "下载失败："+err.Error(), true
		}
		checker.mu.Lock()
		checker.busy, checker.cancelDownload = false, nil
		checker.mu.Unlock()
		checker.setStatus(message, failed)
		if panel.ctx.Err() == nil {
			panel.win.Update(func() { panel.pkg, panel.running, panel.failed, panel.status = pkg, false, failed, message })
		}
	}()
}

func (checker *Checker) setStatus(message string, failed bool) {
	checker.mu.Lock()
	checker.status, checker.failed = message, failed
	refresh, ctx := checker.refresh, checker.ctx
	checker.mu.Unlock()
	if refresh != nil && ctx.Err() == nil {
		refresh()
	}
}

func (panel *updateWindow) install() {
	if panel.installing || panel.ctx.Err() != nil {
		return
	}
	panel.installing = true
	pkg := panel.pkg
	panel.status = "正在重新验证安装包…"
	go func() {
		err := pkg.Verify()
		verified := err == nil
		if panel.ctx.Err() != nil {
			return
		}
		if err == nil {
			err = mygo.Shell.OpenPath(pkg.Path)
		}
		if err == nil {
			panel.checker.record(panel.role, panel.release.Tag, "已请求系统安装")
			panel.checker.setStatus("已请求系统安装，请按系统提示操作", false)
		}
		panel.win.Update(func() {
			if err != nil {
				panel.installing = false
				if !verified {
					panel.pkg = updatepkg.Package{}
				}
				panel.status = "无法打开安装包：" + err.Error()
				panel.failed = true
				return
			}
			panel.status = "请按系统提示完成安装，完成后重新启动应用。"
		})
	}()
}
