package updatepkg

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const maxPackage = 1 << 30

type manifest struct {
	Tag   string           `json:"tag"`
	Files map[string]asset `json:"files"`
}

type asset struct {
	Size      int64    `json:"size"`
	Signature string   `json:"signature"`
	Blocks    []string `json:"blocks,omitempty"`
}

func Filename(role, platform, arch, tag string) string {
	if role != "teacher" && role != "student" || !semver.IsValid(tag) {
		return ""
	}
	rpmArch := map[string]string{"amd64": "x86_64", "arm64": "aarch64", "loong64": "loongarch64"}[arch]
	if rpmArch == "" {
		return ""
	}
	version := strings.TrimPrefix(tag, "v")
	prefix := "matrixclass-" + role
	switch platform {
	case "windows", "win7":
		return prefix + "-" + platform + "-" + arch + "-" + version + "-setup.exe"
	case "darwin":
		return "matrixclass-macos-universal.dmg"
	case "deb":
		return prefix + "_" + version + "_" + arch + ".deb"
	case "rpm":
		return prefix + "-" + version + "-1." + rpmArch + ".rpm"
	}
	return ""
}

func publicKey(encoded string) (ed25519.PublicKey, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("更新公钥无效")
	}
	return ed25519.PublicKey(key), nil
}

func Sign(dir, tag, public, secret string) error {
	key, err := publicKey(public)
	if err != nil {
		return err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(secret))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return errors.New("更新私钥无效")
	}
	private := ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize])
	if !private.Equal(ed25519.PrivateKey(raw)) || !key.Equal(private.Public()) {
		return errors.New("更新密钥不匹配")
	}
	if !semver.IsValid(tag) {
		return errors.New("版本号无效")
	}
	sign := func(digest []byte) string { return base64.StdEncoding.EncodeToString(ed25519.Sign(private, digest)) }
	index := manifest{Tag: tag, Files: make(map[string]asset)}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasPrefix(name, "matrixclass-") {
			continue
		}
		file, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		hash := sha256.New()
		item := asset{}
		buffer := make([]byte, blockSize)
		for {
			count, readErr := io.ReadFull(file, buffer)
			if count > 0 {
				item.Size += int64(count)
				hash.Write(buffer[:count])
				item.Blocks = append(item.Blocks, blockID(buffer[:count]))
			}
			if readErr == io.EOF || readErr == io.ErrUnexpectedEOF {
				break
			}
			if readErr != nil {
				file.Close()
				return readErr
			}
		}
		file.Close()
		if item.Size == 0 || item.Size > maxPackage {
			return fmt.Errorf("安装包大小异常: %s", name)
		}
		item.Signature = sign(hash.Sum(nil))
		index.Files[name] = item
	}
	if len(index.Files) == 0 {
		return errors.New("没有可签名的发行文件")
	}
	data, err := json.Marshal(index)
	if len(data) > 1<<20 {
		return errors.New("更新清单超过大小限制")
	}
	if err != nil {
		return err
	}
	digest := sha256.Sum256(data)
	if err := os.WriteFile(filepath.Join(dir, "updates.json"), data, 0644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "updates.json.sig"), []byte(sign(digest[:])), 0644)
}

func fetch(ctx context.Context, url string, limit int64, dst io.Writer) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, errors.New("无法连接发布服务器")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("下载失败（HTTP %d）", resp.StatusCode)
	}
	if resp.ContentLength > limit {
		return 0, errors.New("文件超过大小限制")
	}
	size, err := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
	if err != nil || size > limit {
		return 0, errors.New("文件下载不完整或超出限制")
	}
	return size, nil
}

func readAsset(parent context.Context, base, tag, name string, key ed25519.PublicKey) (asset, error) {
	ctx, cancel := context.WithTimeout(parent, 18*time.Second)
	defer cancel()
	var data, signature strings.Builder
	if _, err := fetch(ctx, base+"/updates.json", 1<<20, &data); err != nil {
		return asset{}, err
	}
	if _, err := fetch(ctx, base+"/updates.json.sig", 256, &signature); err != nil {
		return asset{}, err
	}
	verify := func(digest []byte, encoded string) bool {
		sig, err := base64.StdEncoding.DecodeString(encoded)
		return err == nil && ed25519.Verify(key, digest, sig)
	}
	raw := []byte(data.String())
	digest := sha256.Sum256(raw)
	var index manifest
	if !verify(digest[:], signature.String()) || json.Unmarshal(raw, &index) != nil || index.Tag != tag {
		return asset{}, errors.New("更新清单签名或版本不匹配")
	}
	item, ok := index.Files[name]
	if !ok || item.Size <= 0 || item.Size > maxPackage {
		return asset{}, errors.New("未找到匹配的安装包")
	}
	if len(item.Blocks) > 0 && int64(len(item.Blocks)) != (item.Size+blockSize-1)/blockSize {
		return asset{}, errors.New("更新分块清单无效")
	}
	for _, id := range item.Blocks {
		decoded, err := base64.RawURLEncoding.DecodeString(id)
		if err != nil || len(decoded) != sha256.Size || base64.RawURLEncoding.EncodeToString(decoded) != id {
			return asset{}, errors.New("更新分块摘要无效")
		}
	}
	return item, nil
}

func Download(ctx context.Context, base, tag, name, public, dir string, progress func(int)) (string, error) {
	job := Transfer{Bases: []string{base}, Tag: tag, Name: name, Public: public, Dir: dir}
	if progress != nil {
		job.Progress = func(state Progress) {
			if state.Total > 0 && state.Done > 0 {
				progress(int(100 * state.Done / state.Total))
			}
		}
	}
	result, err := job.Run(ctx)
	return result.Path, err
}
