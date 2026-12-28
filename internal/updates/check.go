package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"nexlab/internal/updatepkg"
)

const latestAPI = "https://api.github.com/repos/MatrixClass/MatrixClass/releases/latest"
const releasePage = "https://github.com/MatrixClass/MatrixClass/releases"

type Release struct {
	prefix  string
	Tag     string         `json:"tag_name"`
	Notes   string         `json:"body"`
	Draft   bool           `json:"draft"`
	Preview bool           `json:"prerelease"`
	Assets  []releaseAsset `json:"assets"`
	Newer   bool           `json:"-"`
}

type releaseAsset struct {
	Name string `json:"name"`
}

func check(ctx context.Context, endpoint, page, current string) (Release, error) {
	apiCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(apiCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Release{}, err
	}
	request.Header.Set("User-Agent", "MatrixClass-UpdateCheck")
	request.Header.Set("Accept", "application/vnd.github+json")
	response, err := updatepkg.HTTPClient().Do(request)
	if err != nil {
		if ctx.Err() == nil {
			return checkRedirect(ctx, page, current)
		}
		return Release{}, errors.New("无法连接更新源，请检查网络或切换来源")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusTooManyRequests {
		return checkRedirect(ctx, page, current)
	}
	if response.StatusCode != http.StatusOK {
		return Release{}, fmt.Errorf("检查失败（HTTP %d）", response.StatusCode)
	}
	var result Release
	data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(data) > 1<<20 || json.Unmarshal(data, &result) != nil {
		return Release{}, errors.New("无法读取发布信息，请尝试切换更新源")
	}
	return compare(result, current)
}

func checkRedirect(ctx context.Context, page, current string) (Release, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, page+"/latest", nil)
	if err != nil {
		return Release{}, err
	}
	client := *updatepkg.HTTPClient()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(request)
	if err != nil {
		return Release{}, errors.New("无法连接更新源，请检查网络或切换来源")
	}
	defer response.Body.Close()
	location, err := response.Location()
	if err != nil || response.StatusCode < 300 || response.StatusCode >= 400 || !strings.HasPrefix(location.String(), page+"/tag/") {
		return Release{}, errors.New("无法获取正式版，请稍后重试")
	}
	return compare(Release{Tag: strings.TrimPrefix(location.String(), page+"/tag/"), Notes: "请在官方发布页查看更新说明。"}, current)
}

func compare(result Release, current string) (Release, error) {
	if result.Draft || result.Preview || !semver.IsValid(result.Tag) || semver.Prerelease(result.Tag) != "" {
		return Release{}, errors.New("未获取到有效的正式版信息")
	}
	local := "v" + strings.TrimPrefix(strings.TrimSpace(current), "v")
	if !semver.IsValid(local) {
		return Release{}, fmt.Errorf("当前为开发版，最新正式版 %s", result.Tag)
	}
	result.Newer = semver.Compare(result.Tag, local) > 0
	return result, nil
}

type Checker struct {
	mu                        sync.Mutex
	ctx                       context.Context
	role                      string
	endpoint, current, status string
	startupSource             Source
	busy, manual              bool
	failed                    bool
	history                   []string
	cancelDownload            context.CancelFunc
	refresh                   func()
	notify                    func(Release)
}

func (checker *Checker) Start(ctx context.Context, current string, automatic bool, refresh func()) {
	checker.mu.Lock()
	if checker.ctx != nil {
		checker.mu.Unlock()
		return
	}
	checker.ctx, checker.current, checker.refresh = ctx, current, refresh
	if checker.endpoint == "" {
		checker.endpoint = latestAPI
	}
	checker.mu.Unlock()
	if automatic {
		checker.run(false, checker.startupSource)
	}
}

func (checker *Checker) Busy() bool {
	checker.mu.Lock()
	defer checker.mu.Unlock()
	return checker.busy
}

func (checker *Checker) Status() string {
	checker.mu.Lock()
	defer checker.mu.Unlock()
	return checker.status
}

func (checker *Checker) clearStatus() {
	checker.mu.Lock()
	defer checker.mu.Unlock()
	if !checker.busy {
		checker.status = ""
		checker.failed = false
	}
}

func (checker *Checker) Manual() { checker.run(true, checker.startupSource) }

func (checker *Checker) run(manual bool, source Source) {
	checker.mu.Lock()
	if checker.ctx == nil || checker.ctx.Err() != nil {
		checker.mu.Unlock()
		return
	}
	if checker.busy {
		checker.manual = checker.manual || manual
		checker.mu.Unlock()
		return
	}
	prefix, err := source.Prefix()
	if err != nil {
		checker.status = err.Error()
		checker.mu.Unlock()
		return
	}
	checker.busy, checker.manual, checker.status = true, manual, "正在检查更新…"
	checker.failed = false
	parent, endpoint, current := checker.ctx, checker.endpoint, checker.current
	checker.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(parent, 12*time.Second)
		defer cancel()
		query := queryPrefix(prefix)
		result, err := check(ctx, query+endpoint, query+releasePage, current)
		result.prefix = prefix
		checker.mu.Lock()
		missing := ""
		if err == nil && result.Newer && assetName(checker.role, result) == "" {
			// 新版本没有给当前系统打包（如 1.1.6 的 macOS、缺少 deb/rpm 的发行版）：
			// 不算可更新的版本，不弹更新提醒。
			missing, result.Newer = result.Tag, false
		}
		checker.busy = false
		checker.failed = err != nil && checker.manual
		switch {
		case err != nil && !checker.manual:
			checker.status = ""
		case err != nil:
			checker.status = err.Error()
		case result.Newer:
			checker.status = "发现新版本 " + result.Tag
		case missing != "" && checker.manual:
			checker.status = "新版本 " + missing + " 暂未提供当前系统的安装包"
		default:
			checker.status = "已是最新版本"
		}
		refresh, notify := checker.refresh, checker.notify
		checker.mu.Unlock()
		if parent.Err() != nil {
			return
		}
		if refresh != nil {
			refresh()
		}
		if err == nil && result.Newer && notify != nil {
			notify(result)
		}
	}()
}
