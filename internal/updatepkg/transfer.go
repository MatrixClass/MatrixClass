package updatepkg

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const blockSize = 1 << 20

type Transfer struct {
	Bases                         []string
	Tag, Name, Public, Cache, Dir string
	Progress                      func(Progress)
}

type Progress struct {
	Done, Total, Reused int64
	Attempt             int
	Speed               float64
}

type Package struct {
	Path string
	key  ed25519.PublicKey
	item asset
}

func (pkg Package) Verify() error {
	info, err := os.Lstat(pkg.Path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != pkg.item.Size {
		return errors.New("安装包不存在或大小已改变")
	}
	file, err := os.Open(pkg.Path)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	count, err := io.Copy(hash, io.LimitReader(file, pkg.item.Size+1))
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(pkg.item.Signature)
	if err != nil || count != pkg.item.Size || !ed25519.Verify(pkg.key, hash.Sum(nil), sig) {
		return errors.New("安装包签名验证失败")
	}
	return nil
}

func blockID(data []byte) string {
	digest := sha256.Sum256(data)
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

func blockName(id string) string {
	digest, _ := base64.RawURLEncoding.DecodeString(id)
	return hex.EncodeToString(digest) + ".block"
}

func (job Transfer) Run(ctx context.Context) (Package, error) {
	key, err := publicKey(job.Public)
	if err != nil {
		return Package{}, err
	}
	if !filepath.IsLocal(job.Name) || filepath.Base(job.Name) != job.Name || !strings.HasPrefix(job.Name, "matrixclass-") || len(job.Bases) == 0 {
		return Package{}, errors.New("安装包名称或来源无效")
	}
	if job.Cache != "" {
		if err := os.MkdirAll(job.Cache, 0700); err != nil {
			job.Cache = ""
		} else {
			prune(job.Cache)
		}
	}
	for index, base := range job.Bases {
		if ctx.Err() != nil {
			return Package{}, ctx.Err()
		}
		if job.Progress != nil {
			job.Progress(Progress{Attempt: index + 1})
		}
		var item asset
		item, err = readAsset(ctx, base, job.Tag, job.Name, key)
		if err != nil {
			continue
		}
		if err = checkSpace(job.Dir, item.Size); err != nil {
			return Package{}, err
		}
		if job.Cache != "" && checkSpace(job.Cache, 2*item.Size) != nil {
			job.Cache = ""
		}
		var result Package
		result, err = job.receive(ctx, base, item, key, index+1)
		if err == nil {
			return result, nil
		}
		var local *os.PathError
		if errors.As(err, &local) {
			return Package{}, err
		}
	}
	return Package{}, err
}

func (job Transfer) receive(ctx context.Context, base string, item asset, key ed25519.PublicKey, attempt int) (Package, error) {
	folder, err := os.MkdirTemp(job.Dir, "MatrixClass-")
	if err != nil {
		return Package{}, err
	}
	partial := filepath.Join(folder, "download.part")
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		os.Remove(folder)
		return Package{}, err
	}
	defer os.Remove(folder)
	defer os.Remove(partial)
	err = job.stream(ctx, base+"/"+job.Name, item, file, attempt)
	closeErr := file.Close()
	if err != nil {
		return Package{}, err
	}
	if closeErr != nil {
		return Package{}, closeErr
	}
	pkg := Package{Path: partial, key: key, item: item}
	if err := pkg.Verify(); err != nil {
		return Package{}, err
	}
	if err := ctx.Err(); err != nil {
		return Package{}, err
	}
	pkg.Path = filepath.Join(folder, job.Name)
	if err := os.Rename(partial, pkg.Path); err != nil {
		return Package{}, err
	}
	return pkg, nil
}

func (job Transfer) stream(ctx context.Context, url string, item asset, file *os.File, attempt int) error {
	state := Progress{Total: item.Size, Attempt: attempt}
	buffer := make([]byte, blockSize)
	start := time.Now()
	var body io.ReadCloser
	var end int64
	defer func() {
		if body != nil {
			body.Close()
		}
	}()
	for index := 0; state.Done < item.Size; index++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		length := min(int64(blockSize), item.Size-state.Done)
		chunk := buffer[:length]
		id := ""
		if len(item.Blocks) > 0 {
			id = item.Blocks[index]
		}
		if state.Done == end && body != nil {
			body.Close()
			body = nil
		}
		if body == nil && job.cached(id, chunk) {
			state.Reused += length
		} else {
			if body == nil {
				end = item.Size
				if job.Cache != "" {
					for next := index + 1; next < len(item.Blocks); next++ {
						if info, err := os.Lstat(filepath.Join(job.Cache, blockName(item.Blocks[next]))); err == nil && info.Mode().IsRegular() {
							end = int64(next) * blockSize
							break
						}
					}
				}
				var err error
				body, end, err = openRange(ctx, url, state.Done, end, item.Size)
				if err != nil {
					return err
				}
			}
			if _, err := io.ReadFull(body, chunk); err != nil {
				return errors.New("连接中断，可重试续传")
			}
			if id != "" {
				if blockID(chunk) != id {
					return errors.New("下载分块校验失败")
				}
				job.store(id, chunk)
			}
		}
		if _, err := file.Write(chunk); err != nil {
			return err
		}
		state.Done += length
		state.Speed = float64(state.Done-state.Reused) / time.Since(start).Seconds()
		if job.Progress != nil {
			job.Progress(state)
		}
	}
	return nil
}

func openRange(ctx context.Context, url string, start, end, total int64) (io.ReadCloser, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	if start != 0 || end != total {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end-1))
	}
	requestCtx, cancel := context.WithCancel(ctx)
	watch := time.AfterFunc(30*time.Second, cancel)
	resp, err := http.DefaultClient.Do(req.WithContext(requestCtx))
	if err != nil {
		watch.Stop()
		cancel()
		return nil, 0, errors.New("无法连接下载源")
	}
	body := &timedBody{ReadCloser: resp.Body, watch: watch, cancel: cancel}
	if resp.StatusCode == http.StatusOK && (resp.ContentLength < 0 || resp.ContentLength == total) {
		if _, err := io.CopyN(io.Discard, body, start); err == nil {
			return body, total, nil
		}
	} else if resp.StatusCode == http.StatusPartialContent && resp.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", start, end-1, total) {
		return body, end, nil
	}
	body.Close()
	return nil, 0, fmt.Errorf("下载源响应异常（HTTP %d）", resp.StatusCode)
}

type timedBody struct {
	io.ReadCloser
	watch  *time.Timer
	cancel context.CancelFunc
}

func (body *timedBody) Read(buffer []byte) (int, error) {
	count, err := body.ReadCloser.Read(buffer)
	if count > 0 {
		body.watch.Reset(30 * time.Second)
	}
	return count, err
}

func (body *timedBody) Close() error {
	body.watch.Stop()
	body.cancel()
	return body.ReadCloser.Close()
}

func (job Transfer) cached(id string, chunk []byte) bool {
	if job.Cache == "" || id == "" {
		return false
	}
	path := filepath.Join(job.Cache, blockName(id))
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(chunk)) {
		return false
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	_, err = io.ReadFull(file, chunk)
	return err == nil && blockID(chunk) == id
}

func (job Transfer) store(id string, chunk []byte) {
	if job.Cache == "" {
		return
	}
	file, err := os.CreateTemp(job.Cache, "chunk-*.tmp")
	if err != nil {
		return
	}
	defer os.Remove(file.Name())
	_, err = file.Write(chunk)
	if file.Close() == nil && err == nil {
		os.Rename(file.Name(), filepath.Join(job.Cache, blockName(id)))
	}
}

func prune(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		name := entry.Name()
		digest, ext := strings.CutSuffix(name, ".block")
		raw, err := hex.DecodeString(digest)
		isBlock := ext && err == nil && len(raw) == sha256.Size
		if !entry.Type().IsRegular() || !(isBlock || strings.HasPrefix(name, "chunk-") && strings.HasSuffix(name, ".tmp")) {
			continue
		}
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > 14*24*time.Hour {
			os.Remove(filepath.Join(dir, name))
		}
	}
}
