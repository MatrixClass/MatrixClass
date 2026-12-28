package updates

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"nexlab/internal/updatepkg"
)

func TestReleaseHasAsset(t *testing.T) {
	listed := Release{Assets: []releaseAsset{{Name: "matrixclass-student-win7-amd64-1.1.4-setup.exe"}}}
	if !listed.hasAsset("matrixclass-student-win7-amd64-1.1.4-setup.exe") {
		t.Fatal("listed asset not found")
	}
	if listed.hasAsset("matrixclass-student-win7-amd64-1.1.5-setup.exe") {
		t.Fatal("missing asset reported present")
	}
	if !(Release{}).hasAsset("anything") {
		t.Fatal("release without assets must be taken to have it")
	}
}

func TestUpdateSources(t *testing.T) {
	for _, raw := range []string{"", "https://ghfast.top/", "https://gh-proxy.com/", "https://ghproxy.net/", "https://mirror.example.org/github/"} {
		source := NewSource(raw)
		prefix, err := source.Prefix()
		if err != nil || prefix != raw {
			t.Fatalf("%q: %q %v", raw, prefix, err)
		}
		result := Release{Tag: "v1.2.3", prefix: prefix}
		if result.downloadBase() != raw+releasePage+"/download/v1.2.3" {
			t.Fatal(result.downloadBase())
		}
	}
	for _, raw := range []string{"http://example.org", "https://user:pass@example.org", "https://example.org/?token=x", "https://example.org/#invalid", "https:///"} {
		if _, err := NewSource(raw).Prefix(); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}

func TestMirrorPicker(t *testing.T) {
	for _, host := range []string{"ghfast.top", "gh-proxy.com", "ghproxy.net"} {
		source := NewSource("")
		checker := new(Checker)
		tester := ui.NewTester(func(c *ui.Context) {
			ui.Column(c).Fill().Children(func() { checker.View(c, nil, &source, nil) })
		}, 420, 340)
		tester.Frame()
		if err := tester.Click("GitHub 直连"); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
		if err := tester.Click("镜像 · " + host); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
		prefix, err := source.Prefix()
		if err != nil || prefix != "https://"+host+"/" || NewSource(prefix).mode != source.mode {
			t.Fatalf("%s: %q %v", host, prefix, err)
		}
	}
}

// 检查更新 must use the proxy typed into the field, without saving the
// settings modal first (issue #4 workflow).
func TestCheckButtonAppliesTypedProxy(t *testing.T) {
	defer updatepkg.SetProxy("")
	if err := updatepkg.SetProxy(""); err != nil {
		t.Fatal(err)
	}
	source := NewSource("")
	proxy := "192.168.180.1:8888"
	checker := new(Checker)
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { checker.View(c, nil, &source, &proxy) })
	}, 520, 360)
	tester.Frame()
	if err := tester.Click("检查更新"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if updatepkg.HTTPClient() == http.DefaultClient {
		t.Fatal("检查更新 did not apply the typed proxy")
	}
	// An invalid draft must not replace the working proxy.
	proxy = "ftp://127.0.0.1:21"
	tester.Frame()
	if err := tester.Click("检查更新"); err != nil {
		t.Fatal(err)
	}
	if updatepkg.HTTPClient() == http.DefaultClient {
		t.Fatal("invalid proxy dropped the previous proxy")
	}
}

func TestMirrorCheckUsesSelectedPrefix(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/proxy/"+latestAPI {
			t.Errorf("unexpected mirror request: %s", request.URL.Path)
		}
		fmt.Fprint(w, `{"tag_name":"v1.2.3","assets":[{"name":"matrixclass-student-win7-amd64-1.2.3-setup.exe"}]}`)
	}))
	defer server.Close()
	previous := http.DefaultClient
	http.DefaultClient = server.Client()
	defer func() { http.DefaultClient = previous }()
	previousPlatform := platformName
	platformName = func() string { return "win7" }
	defer func() { platformName = previousPlatform }()
	got := make(chan Release, 1)
	checker := Checker{role: "student", notify: func(result Release) { got <- result }}
	checker.Start(t.Context(), "1.0.0", false, nil)
	checker.run(true, NewSource(server.URL+"/proxy"))
	select {
	case result := <-got:
		if result.downloadBase() != server.URL+"/proxy/"+releasePage+"/download/v1.2.3" {
			t.Fatal(result.downloadBase())
		}
		if !result.hasAsset("matrixclass-student-win7-amd64-1.2.3-setup.exe") || len(result.Assets) != 1 {
			t.Fatalf("assets not decoded: %+v", result.Assets)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("mirror failed: %s", checker.Status())
	}
}

func TestReleaseCheck(t *testing.T) {
	for _, test := range []struct {
		current, payload string
		newer, invalid   bool
	}{
		{"1.1.9", `{"tag_name":"v1.1.10","body":"notes"}`, true, false},
		{"v1.1.10", `{"tag_name":"v1.1.10"}`, false, false},
		{"1.2.0", `{"tag_name":"v1.1.10"}`, false, false},
		{"1.2.0-beta.2", `{"tag_name":"v1.2.0"}`, true, false},
		{"1.0.0", `{"tag_name":"v2.0.0-beta.1"}`, false, true},
		{"1.0.0", `{"tag_name":"v2.0.0","draft":true}`, false, true},
		{"1.0.0", `{"tag_name":"v2.0.0","prerelease":true}`, false, true},
		{"1.0.0", `{"tag_name":"invalid"}`, false, true},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, test.payload) }))
		result, err := check(context.Background(), server.URL, server.URL, test.current)
		server.Close()
		if (err != nil) != test.invalid || result.Newer != test.newer {
			t.Fatalf("%s %s: %+v %v", test.current, test.payload, result, err)
		}
	}
}

func TestDisabledStartupStillAllowsManualCheck(t *testing.T) {
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { started <- struct{}{}; <-release; w.WriteHeader(503) }))
	defer server.Close()
	defer close(release)
	checker := &Checker{endpoint: server.URL}
	finished := make(chan struct{}, 1)
	checker.Start(context.Background(), "1.0.0", false, func() { finished <- struct{}{} })
	if checker.Busy() {
		t.Fatal("disabled startup ran a check")
	}
	checker.Manual()
	checker.Manual()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("manual check did not start")
	}
	release <- struct{}{}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("no completion")
	}
	if len(started) != 0 || checker.Busy() || checker.Status() == "" {
		t.Fatal("expected one check and visible failure")
	}
	source := NewSource("")
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { checker.View(c, nil, &source, nil) })
	}, 420, 220)
	tester.Frame()
	if len(tester.OpenedURLs()) != 0 {
		t.Fatal("failure opened browser without user action")
	}
	if err := tester.Click("前往官网下载"); err != nil {
		t.Fatal(err)
	}
	if urls := tester.OpenedURLs(); len(urls) != 1 || urls[0] != "https://matrix.nexrin.cc/download" {
		t.Fatalf("wrong fallback: %v", urls)
	}
	if err := tester.Click("备用入口"); err != nil {
		t.Fatal(err)
	}
	if urls := tester.OpenedURLs(); len(urls) != 2 || urls[1] != "https://matrix.nexrin.cc/download.html" {
		t.Fatalf("wrong backup: %v", urls)
	}
}

func TestStartupFailureIsSilent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	finished := make(chan struct{}, 1)
	checker := Checker{endpoint: server.URL}
	checker.Start(t.Context(), "1.0.0", true, func() { finished <- struct{}{} })
	select {
	case <-finished:
		if checker.Busy() || checker.Status() != "" {
			t.Fatalf("unexpected startup failure status: %q", checker.Status())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("startup check did not finish")
	}
}

func TestRateLimitFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api":
			w.WriteHeader(http.StatusTooManyRequests)
		case r.Method == http.MethodHead && r.URL.Path == "/latest":
			http.Redirect(w, r, "/tag/v1.2.0", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	result, err := check(t.Context(), server.URL+"/api", server.URL, "1.1.0")
	if err != nil || !result.Newer || result.Tag != "v1.2.0" {
		t.Fatalf("rate limit fallback: %+v %v", result, err)
	}
}

func TestReleaseRedirectAndStartup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			http.Redirect(w, r, "/tag/v2.0.0", http.StatusFound)
			return
		}
		fmt.Fprint(w, `{"tag_name":"v2.0.0","body":"release notes"}`)
	}))
	defer server.Close()
	result, err := checkRedirect(context.Background(), server.URL, "1.0.0")
	if err != nil || !result.Newer || result.Tag != "v2.0.0" {
		t.Fatalf("fallback: %+v %v", result, err)
	}
	got := make(chan Release, 1)
	checker := Checker{role: "student", endpoint: server.URL, notify: func(release Release) { got <- release }}
	checker.Start(context.Background(), "1.0.0", true, nil)
	select {
	case found := <-got:
		if found.Notes != "release notes" {
			t.Fatal(found)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no startup notice")
	}
}

func TestReleaseWithoutPlatformAssetIsNotAnUpdate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v1.1.6","assets":[{"name":"matrixclass-student-windows-amd64-1.1.6-setup.exe"}]}`)
	}))
	defer server.Close()
	previousPlatform := platformName
	platformName = func() string { return "darwin" }
	defer func() { platformName = previousPlatform }()
	notified := make(chan Release, 1)
	checker := Checker{role: "student", endpoint: server.URL, notify: func(r Release) { notified <- r }}
	checker.Start(t.Context(), "1.1.5", false, nil)
	checker.run(true, NewSource(""))
	select {
	case r := <-notified:
		t.Fatalf("update popup for a release without a macOS asset: %+v", r)
	case <-time.After(200 * time.Millisecond):
	}
	if got := checker.Status(); got != "新版本 v1.1.6 暂未提供当前系统的安装包" {
		t.Fatalf("manual status = %q", got)
	}
	checker2 := Checker{role: "student", endpoint: server.URL, notify: func(r Release) { notified <- r }}
	checker2.Start(t.Context(), "1.1.5", false, nil)
	checker2.run(false, NewSource(""))
	select {
	case r := <-notified:
		t.Fatalf("automatic update popup: %+v", r)
	case <-time.After(200 * time.Millisecond):
	}
	if got := checker2.Status(); got != "已是最新版本" {
		t.Fatalf("automatic status = %q", got)
	}
}
