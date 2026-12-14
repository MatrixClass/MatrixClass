package updates

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"nexlab/internal/updatepkg"
)

func TestUpdateWindowStates(t *testing.T) {
	panel := &updateWindow{release: Release{Tag: "v2.0.0", Notes: strings.Repeat("更新内容\n", 120)}, version: "1.0.0", name: "installer", source: NewSource(""), checker: new(Checker)}
	tester := ui.NewTester(panel.view, 480, 380)
	tester.Frame()
	if !tester.HasText("下载并验证安装包") || !tester.HasText("更新内容") || tester.HasText("打开安装程序") {
		t.Fatal(tester.Texts())
	}
	panel.running = true
	panel.progress = updatepkg.Progress{Done: 1 << 20, Total: 3 << 20, Speed: 1 << 20, Attempt: 1}
	tester.Frame()
	if !tester.HasText("取消下载") || !tester.HasText("剩余") || !tester.HasText("MiB/s") {
		t.Fatal(tester.Texts())
	}
	panel.running = false
	panel.pkg.Path = "verified"
	tester.Frame()
	if !tester.HasText("打开安装程序") || !tester.HasText("所在目录") {
		t.Fatal(tester.Texts())
	}
}

func TestDownloadOrder(t *testing.T) {
	urls := Release{Tag: "v1.0.0", prefix: "https://ghproxy.net/"}.bases()
	if len(urls) != 4 || !strings.HasPrefix(urls[0], "https://ghproxy.net/") || !strings.HasPrefix(urls[1], releasePage) {
		t.Fatal(urls)
	}
	if len((Release{Tag: "v1.0.0"}).bases()) != 1 {
		t.Fatal("direct mode must not contact third parties without consent")
	}
}

func TestHistoryIsBoundedAndRoleScoped(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"HOME", "APPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(name, root)
	}
	checker := new(Checker)
	for _, version := range []string{"v1", "v2", "v3", "v4", "v5", "v6"} {
		checker.record("teacher", version, "已验证安装包")
	}
	lines := readHistory("teacher")
	if len(lines) != 5 || !strings.Contains(lines[0], "v6") || !strings.Contains(lines[4], "v2") || len(readHistory("student")) != 0 {
		t.Fatal(lines)
	}
}
