# MatrixClass MyGo fork

This directory is based on `github.com/egoist/mygo` v0.11.1 (tag `v0.11.1`,
2026-12-02). Regenerate it by unpacking that tag and re-applying the patches
below; every patch names its upstream file, so the next bump is a diff of this
file against upstream rather than a re-derivation.

Local changes:

## Windows 7 / 8.1

Upstream targets Windows 10+. These six carry the Win7 support layer:

- `internal/gpu/d3d11/d3d11.go` — `flipModel()` reads the real version through
  `RtlGetNtVersionNumbers`, and `newRenderer` returns an error before asking for
  the flip-model swap chain, which DXGI 1.1 (Windows 7) refuses. The window then
  draws through the CPU renderer instead of a broken swap chain.
- `ui/video/mf_windows.go` — `newEngine` falls back to the Source Reader engine
  when Media Foundation 1.1 has no `IMFMediaEngine`.
- `ui/video/mf7_windows.go` (new file) — that engine: Source Reader and the
  system H.264 decoder, NV12 frames into a ring, sound through `audio`.
- `internal/windows/menudraw.go` — `SystemParametersInfoForDpi` is Windows 8.1+;
  guard the call with `has()` so the menu font falls back instead of panicking
  on a missing export.
- `internal/windows/nowplaying.go` — WinRT (`combase.dll`) is Windows 8+; return
  no media controls when the exports are missing.
- `single_instance.go` — AF_UNIX arrived with Windows 10, so
  `singleInstanceCanForward()` probes for it; Windows 7 / 8.1 keep only the lock
  file and a second launch exits instead of waiting forever for a socket that
  never opens.

## LoongArch64 Linux

- Extend Linux native-backend build constraints to include `loong64` (162
  `//go:build` lines).
- Add the LoongArch64 Linux `memfd_create` syscall number (279) used by the
  video backend, in `ui/video/memfd_linux_loong64.go` (new file).

## Build tag

The upstream `mygo_nowebview` tag is renamed `nexlab_nowebview` (4 files) to
match how this project builds.

The upstream MIT license and notices are retained in this directory. The fork is
used through the root module's `replace` directive so Linux LoongArch builds are
reproducible without modifying the Go module cache.

Cross-compilation does not replace real-device validation. A LoongArch Linux
desktop must still be used to verify GTK/WebKitGTK, OpenGL, screen capture,
audio, tray integration, and the distribution's runtime libraries.
