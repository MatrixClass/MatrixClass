//go:build windows

package exitpass

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func isWindows() bool { return true }

// hardenPath replaces the DACL with SYSTEM + Administrators full control and
// Users read-only. Inherited ACEs are removed so a student cannot gain write
// access through a parent folder.
func hardenPath(path string, isDir bool) error {
	adminSID, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return err
	}
	systemSID, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		return err
	}
	usersSID, err := windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	if err != nil {
		return err
	}

	var pinner runtime.Pinner
	defer pinner.Unpin()
	pinner.Pin(adminSID)
	pinner.Pin(systemSID)
	pinner.Pin(usersSID)

	var inheritance uint32
	if isDir {
		inheritance = windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT
	}
	entries := []windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: windows.GENERIC_ALL,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       inheritance,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(adminSID),
			},
		},
		{
			AccessPermissions: windows.GENERIC_ALL,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       inheritance,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(systemSID),
			},
		},
		{
			AccessPermissions: windows.GENERIC_READ | windows.GENERIC_EXECUTE,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       inheritance,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(usersSID),
			},
		},
	}
	acl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, acl, nil)
}

func replaceFile(src, dst string) error {
	return windows.MoveFileEx(syscall.StringToUTF16Ptr(src), syscall.StringToUTF16Ptr(dst), windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

const (
	seeMaskNoCloseProcess = 0x00000040
	seeMaskNoZoneCheck    = 0x00000800
	swHide                = 0
)

// shellExecuteInfo mirrors SHELLEXECUTEINFOW. Pointer-sized fields keep the
// same alignment as the Win32 structure on both 32-bit and 64-bit Windows.
type shellExecuteInfo struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       uintptr
}

var (
	shell32             = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW = shell32.NewProc("ShellExecuteExW")
)

func runElevated(args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	params, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return err
	}
	info := shellExecuteInfo{
		fMask:        seeMaskNoCloseProcess | seeMaskNoZoneCheck,
		lpVerb:       verb,
		lpFile:       file,
		lpParameters: params,
		nShow:        swHide,
	}
	info.cbSize = uint32(unsafe.Sizeof(info))
	r1, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info)))
	if r1 == 0 {
		if errors.Is(callErr, syscall.Errno(windows.ERROR_CANCELLED)) {
			return errors.New("用户取消了管理员授权")
		}
		return callErr
	}
	if info.hProcess == 0 {
		return errors.New("提权进程未返回句柄")
	}
	handle := windows.Handle(info.hProcess)
	defer windows.CloseHandle(handle)
	if _, err := windows.WaitForSingleObject(handle, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(handle, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("提权写入退出密码失败 (exit code %d)", code)
	}
	return nil
}

// serviceSaveHash asks the student service to write hash; it returns
// errAdminUnavailable (or the pipe error) when the service is not there.
func serviceSaveHash(hash string) error {
	if !IsSupportedHash(hash) {
		return ErrInvalidHash
	}
	return pipeAdminRequest("SAVE " + hash)
}

func elevateSaveHash(hash string) (error, bool) {
	if !IsSecureHash(hash) {
		return ErrInvalidHash, true
	}
	// Normal path: the LocalSystem student service owns ProgramData and writes
	// on behalf of this ordinary-user client.
	if err := pipeAdminRequest("SAVE " + hash); err == nil {
		return nil, true
	} else if !errors.Is(err, errAdminUnavailable) {
		return err, true
	}
	// No service (e.g. HKLM Run fallback install): ask for UAC elevation.
	if os.Getenv("MATRIXCLASS_NO_ELEVATION") == "1" {
		return errors.New("已禁用管理员授权"), true
	}
	tmp, err := os.CreateTemp("", "matrixclass-exitpass-*.hash")
	if err != nil {
		return err, true
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.WriteString(hash + "\n"); err != nil {
		tmp.Close()
		return err, true
	}
	if err := tmp.Close(); err != nil {
		return err, true
	}
	if err := runElevated("--store-exit-password", tmpName); err != nil {
		return err, true
	}
	return nil, true
}

func elevateClearPassword() (error, bool) {
	if err := pipeAdminRequest("CLEAR"); err == nil {
		return nil, true
	} else if !errors.Is(err, errAdminUnavailable) {
		return err, true
	}
	if os.Getenv("MATRIXCLASS_NO_ELEVATION") == "1" {
		return errors.New("已禁用管理员授权"), true
	}
	err := runElevated("--clear-exit-password")
	return err, true
}

// SecurePath returns %ProgramData%\MatrixClass\student-exit-password when the
// environment provides ProgramData.
func SecurePath() string {
	programData := os.Getenv("ProgramData")
	if programData == "" {
		programData = `C:\ProgramData`
	}
	return filepath.Join(programData, "MatrixClass", "student-exit-password")
}
