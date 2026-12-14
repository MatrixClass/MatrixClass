package updatepkg

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestResumeAndIncrementalDownload(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(pub)
	root, cache, dest := t.TempDir(), t.TempDir(), t.TempDir()
	data := bytes.Repeat([]byte("x"), 2*blockSize+123)
	var ranges atomic.Int32
	var full atomic.Int32
	files := http.FileServer(http.Dir(root))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if filepath.Ext(r.URL.Path) == ".exe" {
			if r.Header.Get("Range") != "" {
				ranges.Add(1)
			} else {
				full.Add(1)
			}
		}
		files.ServeHTTP(w, r)
	}))
	defer server.Close()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer broken.Close()
	job := Transfer{Bases: []string{broken.URL, server.URL}, Public: key, Cache: cache, Dir: dest}
	prepare := func(tag string) {
		job.Tag = tag
		job.Name = Filename("teacher", "windows", "amd64", tag)
		if err := os.WriteFile(filepath.Join(root, job.Name), data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := Sign(root, tag, key, base64.StdEncoding.EncodeToString(priv)); err != nil {
			t.Fatal(err)
		}
	}
	prepare("v1.2.0")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	job.Progress = func(state Progress) {
		if state.Done >= blockSize {
			cancel()
		}
	}
	if _, err := job.Run(ctx); err == nil {
		t.Fatal("cancelled download published")
	}
	job.Progress = nil
	first, err := job.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if ranges.Load() == 0 {
		t.Fatal("did not resume")
	}
	if err := first.Verify(); err != nil {
		t.Fatal(err)
	}
	data[blockSize+1] = 'y'
	prepare("v1.3.0")
	ranges.Store(0)
	full.Store(0)
	second, err := job.Run(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if full.Load() != 0 || ranges.Load() != 1 {
		t.Fatalf("incremental: full %d range %d", full.Load(), ranges.Load())
	}
	if raw, err := os.ReadFile(second.Path); err != nil || !bytes.Equal(raw, data) {
		t.Fatal("wrong reconstruction")
	}
	if err := os.WriteFile(second.Path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if second.Verify() == nil {
		t.Fatal("modified installer accepted")
	}
}

func TestPruneOnlyExpiredUpdaterFiles(t *testing.T) {
	root := t.TempDir()
	old := time.Now().Add(-15 * 24 * time.Hour)
	for _, name := range []string{blockName(blockID([]byte("data"))), "lecture.block", "matrixclass-setup.exe", "recent.tmp"} {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	prune(root)
	remaining, err := os.ReadDir(root)
	if err != nil || len(remaining) != 3 {
		t.Fatalf("unexpected cleanup: %v %v", remaining, err)
	}
}

func TestRejectWrongRange(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Range", "bytes 0-4/10")
		w.WriteHeader(http.StatusPartialContent)
		w.Write([]byte("12345"))
	}))
	defer server.Close()
	if body, _, err := openRange(t.Context(), server.URL, 5, 10, 10); err == nil {
		body.Close()
		t.Fatal("accepted mismatched range")
	}
}
