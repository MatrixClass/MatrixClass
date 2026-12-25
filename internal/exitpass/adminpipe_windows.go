//go:build windows

package exitpass

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The student client runs as an ordinary user; the LocalSystem service that
// supervises it owns %ProgramData%\MatrixClass and performs exit-password
// writes on its behalf over this pipe. Only the supervised client process is
// accepted, so other local processes cannot rewrite the password.
const adminPipeName = `\\.\pipe\MatrixClassStudentAdmin`

var errAdminUnavailable = errors.New("exitpass: 学生端服务不可用")

// ServeAdminPipe serves SAVE/CLEAR requests until the service process exits.
// allowedPID reports the client process the service is currently supervising.
func ServeAdminPipe(store *Store, allowedPID func() uint32) {
	sd, err := windows.SecurityDescriptorFromString(
		"D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;IU)")
	if err != nil {
		return
	}
	sa := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	name, err := windows.UTF16PtrFromString(adminPipeName)
	if err != nil {
		return
	}
	for {
		h, err := windows.CreateNamedPipe(name,
			windows.PIPE_ACCESS_DUPLEX,
			windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT,
			windows.PIPE_UNLIMITED_INSTANCES, 4096, 4096, 0, &sa)
		if err != nil {
			return
		}
		if err := windows.ConnectNamedPipe(h, nil); err != nil && !errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			_ = windows.CloseHandle(h)
			continue
		}
		go handleAdminClient(h, store, allowedPID)
	}
}

func handleAdminClient(h windows.Handle, store *Store, allowedPID func() uint32) {
	defer windows.CloseHandle(h)
	var pid uint32
	if err := windows.GetNamedPipeClientProcessId(h, &pid); err != nil || allowedPID == nil || pid == 0 || pid != allowedPID() {
		pipeReply(h, "ERR not authorized")
		return
	}
	line, err := pipeReadLine(h)
	if err != nil {
		pipeReply(h, "ERR read request")
		return
	}
	fields := strings.Fields(line)
	if len(fields) == 2 && fields[0] == "SAVE" {
		if !IsSupportedHash(fields[1]) {
			pipeReply(h, "ERR invalid hash")
			return
		}
		if err := store.SaveDirect(fields[1]); err != nil {
			pipeReply(h, "ERR "+err.Error())
			return
		}
		pipeReply(h, "OK")
		return
	}
	if len(fields) == 1 && fields[0] == "CLEAR" {
		if err := store.ClearDirect(); err != nil {
			pipeReply(h, "ERR "+err.Error())
			return
		}
		pipeReply(h, "OK")
		return
	}
	pipeReply(h, "ERR unknown request")
}

func pipeReadLine(h windows.Handle) (string, error) {
	var out []byte
	buf := make([]byte, 1)
	for len(out) < 512 {
		var n uint32
		if err := windows.ReadFile(h, buf, &n, nil); err != nil {
			return "", err
		}
		if n == 0 {
			break
		}
		if buf[0] == '\n' {
			return strings.TrimRight(string(out), "\r"), nil
		}
		out = append(out, buf[0])
	}
	if len(out) == 0 {
		return "", errors.New("empty request")
	}
	return strings.TrimRight(string(out), "\r"), nil
}

func pipeReply(h windows.Handle, text string) {
	b := []byte(text + "\n")
	var n uint32
	_ = windows.WriteFile(h, b, &n, nil)
}

// pipeAdminRequest sends one request line to the service pipe and waits for
// its reply. errAdminUnavailable means no service is listening.
func pipeAdminRequest(req string) error {
	name, err := windows.UTF16PtrFromString(adminPipeName)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			if errors.Is(err, windows.ERROR_PIPE_BUSY) && time.Now().Before(deadline) {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			return fmt.Errorf("%w: %v", errAdminUnavailable, err)
		}
		reply, err := pipeExchange(h, req)
		_ = windows.CloseHandle(h)
		if err != nil {
			return err
		}
		if reply == "OK" {
			return nil
		}
		return errors.New(strings.TrimPrefix(reply, "ERR "))
	}
}

func pipeExchange(h windows.Handle, req string) (string, error) {
	b := []byte(req + "\n")
	var n uint32
	if err := windows.WriteFile(h, b, &n, nil); err != nil {
		return "", err
	}
	var out []byte
	buf := make([]byte, 1)
	for len(out) < 512 {
		var rn uint32
		if err := windows.ReadFile(h, buf, &rn, nil); err != nil {
			return "", err
		}
		if rn == 0 || buf[0] == '\n' {
			break
		}
		out = append(out, buf[0])
	}
	return strings.TrimRight(string(out), "\r"), nil
}
