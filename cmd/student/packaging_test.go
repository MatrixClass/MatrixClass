package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// repoFile reads a file relative to the repository root.
func repoFile(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

func mustContain(t *testing.T, name, content string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(content, want) {
			t.Errorf("%s does not contain %q", name, want)
		}
	}
}

func mustNotContain(t *testing.T, name, content string, unwanted ...string) {
	t.Helper()
	for _, bad := range unwanted {
		if strings.Contains(content, bad) {
			t.Errorf("%s still contains %q", name, bad)
		}
	}
}

func TestPackagingNoSeparateGuardModule(t *testing.T) {
	for _, rel := range []string{
		".github/workflows/ci.yml",
		"scripts/build-windows.sh",
		"scripts/build-windows.ps1",
		"packaging/windows/matrixclass-role.nsi",
	} {
		content := repoFile(t, rel)
		name := filepath.Base(rel)
		// 旧版独立守护程序：升级/卸载时仍要清理旧进程，但不应再构建或安装。
		mustNotContain(t, name, content,
			"matrixclass-guard-windows-",
			`"guard")`,
			"File /oname=matrixclass-guard.exe",
			"`./cmd/guard`",
		)
		if rel != "packaging/windows/matrixclass-role.nsi" {
			mustNotContain(t, name, content, "matrixclass-guard")
		}
	}
	if _, err := os.Stat(filepath.Join("..", "guard")); !os.IsNotExist(err) {
		t.Fatalf("cmd/guard should be gone, stat err = %v", err)
	}
}

func TestPackagingWindowsInstallsEmbeddedWatchdogService(t *testing.T) {
	nsi := repoFile(t, "packaging/windows/matrixclass-role.nsi")
	mustContain(t, "matrixclass-role.nsi", nsi,
		`-service install`,
		`-service uninstall`,
		`taskkill.exe" /F /IM matrixclass-student.exe`,
	)
}

func TestPackagingWindowsUninstallDropsProgramData(t *testing.T) {
	nsi := repoFile(t, "packaging/windows/matrixclass-role.nsi")
	mustContain(t, "matrixclass-role.nsi", nsi,
		`ReadEnvStr $0 "ProgramData"`,
		`RMDir /r "$0\MatrixClass"`,
	)
}

func TestPackagingLinuxHelperSupervises(t *testing.T) {
	helper := repoFile(t, "packaging/linux/matrixclass-student-helper.sh")
	mustContain(t, "matrixclass-student-helper.sh", helper,
		"supervise) do_supervise ;;",
		"do_launch -no-watchdog",
		"trap 'exit 0' TERM INT",
		`-p Class --value`,
		`[ "$class" != user ]`,
		`[ "$uid" -ge 1000 ]`,
	)
	if _, err := exec.LookPath("sh"); err == nil {
		for _, rel := range []string{
			"packaging/linux/matrixclass-student-helper.sh",
			"packaging/linux/install.sh",
			"packaging/linux/uninstall.sh",
			"scripts/build-linux-distro-packages.sh",
		} {
			path := filepath.Join("..", "..", filepath.FromSlash(rel))
			if out, err := exec.Command("sh", "-n", path).CombinedOutput(); err != nil {
				t.Errorf("sh -n %s: %v\n%s", rel, err, out)
			}
		}
	}
}

func TestPackagingLinuxSystemService(t *testing.T) {
	unit := repoFile(t, "packaging/linux/matrixclass-student-system.service")
	mustContain(t, "matrixclass-student-system.service", unit,
		"ExecStart=/opt/matrixclass/matrixclass-student-helper supervise",
		"Restart=always",
		"RestartSec=2",
		"After=graphical.target",
		"WantedBy=multi-user.target",
		"Environment=GOWORK=off",
	)
	// 兼容旧文案：默认的桌面登录自启（/etc/xdg/autostart）保留。
	autostart := repoFile(t, "packaging/linux/matrixclass-student-autostart.desktop")
	mustContain(t, "matrixclass-student-autostart.desktop", autostart, "Exec=/opt/matrixclass/matrixclass-student")

	// 安装包必须带上系统级 unit。
	for _, rel := range []string{"scripts/build-linux-package.sh", "scripts/build-linux-package.ps1"} {
		mustContain(t, filepath.Base(rel), repoFile(t, rel), "matrixclass-student-system.service")
	}

	distro := repoFile(t, "scripts/build-linux-distro-packages.sh")
	mustContain(t, "build-linux-distro-packages.sh", distro,
		"install -m 0644 \"$stage/matrixclass-student-system.service\" \"$root/lib/systemd/system/matrixclass-student.service\"",
		"systemctl enable matrixclass-student.service",
		"systemctl disable --now matrixclass-student.service",
		"install -D -m 0644 matrixclass-student-system.service %{buildroot}%{_prefix}/lib/systemd/system/matrixclass-student.service",
	)

	// tar 包安装脚本：root + 默认前缀时安装并启用系统服务。
	install := repoFile(t, "packaging/linux/install.sh")
	mustContain(t, "install.sh", install,
		`install -m 0755 "$script_dir/matrixclass-student-helper.sh" "$prefix/matrixclass-student-helper"`,
		`install -m 0644 "$script_dir/matrixclass-student-system.service" /etc/systemd/system/matrixclass-student.service`,
		"systemctl enable matrixclass-student.service",
		`[ "$prefix" = "/opt/matrixclass" ]`,
	)
	uninstall := repoFile(t, "packaging/linux/uninstall.sh")
	mustContain(t, "uninstall.sh", uninstall,
		"systemctl disable --now matrixclass-student.service",
		"rm -f /etc/systemd/system/matrixclass-student.service",
	)
}
