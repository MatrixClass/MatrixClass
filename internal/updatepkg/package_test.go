package updatepkg

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSignedDownload(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(public)
	root := t.TempDir()
	name := Filename("student", "windows", "amd64", "v1.2.0")
	if name != "matrixclass-student-windows-amd64-1.2.0-setup.exe" {
		t.Fatal(name)
	}
	write := func(file, data string) {
		if err := os.WriteFile(filepath.Join(root, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(name, "installer")
	secret := base64.StdEncoding.EncodeToString(private)
	if err := Sign(root, "v1.2.0", key, ""); err == nil {
		t.Fatal("accepted missing private key")
	}
	if err := Sign(root, "v1.2.0", base64.StdEncoding.EncodeToString(make([]byte, 32)), secret); err == nil {
		t.Fatal("accepted mismatched keys")
	}
	if err := Sign(root, "v1.2.0", key, secret); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.FileServer(http.Dir(root)))
	defer server.Close()
	dir := t.TempDir()
	get := func(tag, file string) (string, error) {
		return Download(t.Context(), server.URL, tag, file, key, dir, func(int) {})
	}
	path, err := get("v1.2.0", name)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "installer" {
		t.Fatalf("%q: %v", data, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if _, err := Download(ctx, server.URL, "v1.2.0", name, key, dir, func(int) { cancel() }); err == nil {
		t.Fatal("published cancelled download")
	}
	if _, err := get("v1.2.1", name); err == nil {
		t.Fatal("replayed version")
	}
	if _, err := get("v1.2.0", Filename("teacher", "windows", "amd64", "v1.2.0")); err == nil {
		t.Fatal("wrong role")
	}
	write(name, "tampering")
	if _, err := get("v1.2.0", name); err == nil {
		t.Fatal("tampered installer")
	}
	write(name, "installer")
	write("updates.json.sig", "invalid")
	if _, err := get("v1.2.0", name); err == nil {
		t.Fatal("tampered signature")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatal("failed downloads left files behind")
	}
}

func TestSignedWindows7Download(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(public)
	root := t.TempDir()
	name := Filename("student", "win7", "amd64", "v1.2.0")
	if name != "matrixclass-student-win7-amd64-1.2.0-setup.exe" {
		t.Fatal(name)
	}
	if err := os.WriteFile(filepath.Join(root, name), []byte("installer"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Sign(root, "v1.2.0", key, base64.StdEncoding.EncodeToString(private)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "updates.json"))
	if err != nil {
		t.Fatal(err)
	}
	var index manifest
	if err := json.Unmarshal(data, &index); err != nil {
		t.Fatal(err)
	}
	if _, ok := index.Files[name]; !ok {
		t.Fatalf("manifest missing %s", name)
	}
	server := httptest.NewServer(http.FileServer(http.Dir(root)))
	defer server.Close()
	dir := t.TempDir()
	path, err := Download(t.Context(), server.URL, "v1.2.0", name, key, dir, func(int) {})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "installer" {
		t.Fatalf("%q: %v", got, err)
	}
}

func TestPackageNames(t *testing.T) {
	for platform, want := range map[string]string{
		"deb":     "matrixclass-teacher_1.2.0_arm64.deb",
		"rpm":     "matrixclass-teacher-1.2.0-1.aarch64.rpm",
		"win7":    "matrixclass-teacher-win7-arm64-1.2.0-setup.exe",
		"darwin":  "matrixclass-macos-universal.dmg",
		"unknown": "",
	} {
		if got := Filename("teacher", platform, "arm64", "v1.2.0"); got != want {
			t.Errorf("%s: %s", platform, got)
		}
	}
}
