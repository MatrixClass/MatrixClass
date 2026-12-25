//go:build windows

package exitpass

import (
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdminPipeOnlyAnswersSupervisedClient(t *testing.T) {
	var allowed atomic.Uint32
	go ServeAdminPipe(&Store{}, func() uint32 { return allowed.Load() })

	waitReady := func(pid uint32) {
		allowed.Store(pid)
		deadline := time.Now().Add(3 * time.Second)
		for {
			if err := pipeAdminRequest("CLEAR"); err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("admin pipe not ready for pid %d", pid)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	// No supervised child: the server must refuse the request.
	deadline := time.Now().Add(3 * time.Second)
	for {
		err := pipeAdminRequest("CLEAR")
		if errors.Is(err, errAdminUnavailable) {
			if time.Now().After(deadline) {
				t.Fatal("admin pipe never came up")
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if err == nil || !strings.Contains(err.Error(), "not authorized") {
			t.Fatalf("expected not authorized, got %v", err)
		}
		break
	}

	// Supervised client pid is accepted.
	waitReady(uint32(os.Getpid()))
	if err := pipeAdminRequest("SAVE not-a-hash"); err == nil || !strings.Contains(err.Error(), "invalid hash") {
		t.Fatalf("expected invalid hash error, got %v", err)
	}
}
