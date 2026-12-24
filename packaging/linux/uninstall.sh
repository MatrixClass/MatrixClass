#!/usr/bin/env sh
set -eu

prefix=${PREFIX:-/opt/matrixclass}
bindir=${BINDIR:-/usr/local/bin}
desktopdir=${DESKTOPDIR:-/usr/share/applications}
icondir=${ICONDIR:-/usr/share/icons/hicolor/scalable/apps}
pixmapdir=${PIXMAPDIR:-/usr/share/pixmaps}
systemd_user_dir=${SYSTEMD_USER_DIR:-${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user}

student_bin="$prefix/matrixclass-student"
if [ -x "$student_bin" ]; then
  if ! "$student_bin" --verify-uninstall; then
    echo "学生端退出密码验证失败，已取消卸载" >&2
    exit 1
  fi
fi

if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
  systemctl disable --now matrixclass-student.service >/dev/null 2>&1 || true
fi
rm -f /etc/systemd/system/matrixclass-student.service

# 先停掉学生端和它的内嵌看门狗（同一可执行文件），否则它们会在文件删除后
# 互相拉起。结束后再确认一次。
if [ -x "$student_bin" ]; then
  pkill -f "^$student_bin( |\$)" >/dev/null 2>&1 || true
  sleep 0.3 2>/dev/null || true
  pkill -f "^$student_bin( |\$)" >/dev/null 2>&1 || true
fi

rm -f "$bindir/matrixclass-teacher" "$bindir/matrixclass-student"
rm -f "$desktopdir/matrixclass-teacher.desktop" "$desktopdir/matrixclass-student.desktop"
rm -f "$icondir/matrixclass.svg"
rm -f "$pixmapdir/matrixclass-student.png" "$pixmapdir/matrixclass-teacher.png"
rm -rf "$prefix"
rm -f "$systemd_user_dir/matrixclass-teacher.service" "$systemd_user_dir/matrixclass-student.service"

if command -v systemctl >/dev/null 2>&1; then
  systemctl --user daemon-reload || true
  if [ -d /run/systemd/system ]; then
    systemctl daemon-reload || true
  fi
fi

if command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database "$desktopdir" >/dev/null 2>&1 || true
fi
echo "MatrixClass binaries and desktop entries removed"
echo "User data, configuration, logs and received files were preserved"
