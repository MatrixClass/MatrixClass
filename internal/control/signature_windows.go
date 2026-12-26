//go:build windows

package control

import (
	"errors"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modCrypt32   = windows.NewLazySystemDLL("crypt32.dll")
	procMsgClose = modCrypt32.NewProc("CryptMsgClose")

	modWintrust                             = windows.NewLazySystemDLL("wintrust.dll")
	procCryptCATAdminAcquireContext         = modWintrust.NewProc("CryptCATAdminAcquireContext")
	procCryptCATAdminCalcHashFromFileHandle = modWintrust.NewProc("CryptCATAdminCalcHashFromFileHandle")
	procCryptCATAdminEnumCatalogFromHash    = modWintrust.NewProc("CryptCATAdminEnumCatalogFromHash")
	procCryptCATAdminReleaseCatalogContext  = modWintrust.NewProc("CryptCATAdminReleaseCatalogContext")
	procCryptCATAdminReleaseContext         = modWintrust.NewProc("CryptCATAdminReleaseContext")
	procCryptCATCatalogInfoFromContext      = modWintrust.NewProc("CryptCATCatalogInfoFromContext")
)

type winTrustCatalogInfo struct {
	Size              uint32
	CatalogVersion    uint32
	CatalogFilePath   *uint16
	MemberTag         *uint16
	MemberFilePath    *uint16
	MemberFile        windows.Handle
	CalculatedHash    *byte
	CalculatedHashLen uint32
	CatalogContext    uintptr
	CatAdmin          windows.Handle
}

type catalogInfo struct {
	Size        uint32
	CatalogFile [260]uint16
}

// fileChangeTime returns the NTFS change time (100ns ticks) of path, or 0 when
// it cannot be read. SetFileTime cannot set it, so replacing a whitelisted
// binary and restoring its size and mtime still misses the signature cache.
func fileChangeTime(path string) int64 {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	var info struct {
		CreationTime   int64
		LastAccessTime int64
		LastWriteTime  int64
		ChangeTime     int64
		FileAttributes uint32
	}
	if err := windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return 0
	}
	return info.ChangeTime
}

// verifyCatalog checks whether the file is a member of a system catalog signed
// by a trusted publisher. Windows' own binaries (cmd.exe, notepad.exe, …) are
// catalog-signed instead of carrying an embedded signature, so WinVerifyTrust
// with WTD_CHOICE_FILE alone reports them as unsigned.
func verifyCatalog(path16 *uint16) bool {
	file, err := windows.CreateFile(path16, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(file)
	var catAdmin windows.Handle
	if r1, _, _ := procCryptCATAdminAcquireContext.Call(uintptr(unsafe.Pointer(&catAdmin)), 0, 0); r1 == 0 {
		return false
	}
	defer procCryptCATAdminReleaseContext.Call(uintptr(catAdmin), 0)
	var hashLen uint32
	procCryptCATAdminCalcHashFromFileHandle.Call(uintptr(file), uintptr(unsafe.Pointer(&hashLen)), 0, 0)
	if hashLen == 0 || hashLen > 128 {
		return false
	}
	hash := make([]byte, hashLen)
	if r1, _, _ := procCryptCATAdminCalcHashFromFileHandle.Call(uintptr(file), uintptr(unsafe.Pointer(&hashLen)), uintptr(unsafe.Pointer(&hash[0])), 0); r1 == 0 {
		return false
	}
	hCat, _, _ := procCryptCATAdminEnumCatalogFromHash.Call(uintptr(catAdmin), uintptr(unsafe.Pointer(&hash[0])), uintptr(hashLen), 0, 0)
	if hCat == 0 {
		return false
	}
	defer procCryptCATAdminReleaseCatalogContext.Call(uintptr(catAdmin), hCat, 0)
	ci := catalogInfo{Size: uint32(unsafe.Sizeof(catalogInfo{}))}
	if r1, _, _ := procCryptCATCatalogInfoFromContext.Call(hCat, uintptr(unsafe.Pointer(&ci)), 0); r1 == 0 {
		return false
	}
	const hexDigits = "0123456789ABCDEF"
	tag := make([]uint16, 0, hashLen*2+1)
	for _, b := range hash {
		tag = append(tag, uint16(hexDigits[b>>4]), uint16(hexDigits[b&0x0f]))
	}
	tag = append(tag, 0)
	wci := winTrustCatalogInfo{
		Size:              uint32(unsafe.Sizeof(winTrustCatalogInfo{})),
		CatalogFilePath:   &ci.CatalogFile[0],
		MemberTag:         &tag[0],
		MemberFilePath:    path16,
		MemberFile:        file,
		CalculatedHash:    &hash[0],
		CalculatedHashLen: hashLen,
		CatAdmin:          catAdmin,
	}
	data := windows.WinTrustData{
		Size:                            uint32(unsafe.Sizeof(windows.WinTrustData{})),
		UIChoice:                        windows.WTD_UI_NONE,
		RevocationChecks:                windows.WTD_REVOKE_NONE,
		UnionChoice:                     windows.WTD_CHOICE_CATALOG,
		StateAction:                     windows.WTD_STATEACTION_VERIFY,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&wci),
	}
	verifyErr := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	data.StateAction = windows.WTD_STATEACTION_CLOSE
	_ = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	return verifyErr == nil
}

// verifyExecutable runs WinVerifyTrust (the same check Explorer and SmartScreen
// use) over the file and, when an embedded signature is present, reads the
// signer names for the violation log.
//
// Revocation is not checked on purpose: classroom machines are often offline
// or behind a filtering proxy, and a network timeout must not turn every
// whitelisted application into a "blocked" one.
func verifyExecutable(path string) (SignatureInfo, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return SignatureInfo{}, nil
	}
	path16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return SignatureInfo{}, err
	}
	info := windows.WinTrustFileInfo{
		Size:     uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})),
		FilePath: path16,
	}
	data := windows.WinTrustData{
		Size:                            uint32(unsafe.Sizeof(windows.WinTrustData{})),
		UIChoice:                        windows.WTD_UI_NONE,
		RevocationChecks:                windows.WTD_REVOKE_NONE,
		UnionChoice:                     windows.WTD_CHOICE_FILE,
		StateAction:                     windows.WTD_STATEACTION_VERIFY,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&info),
	}
	verifyErr := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	data.StateAction = windows.WTD_STATEACTION_CLOSE
	_ = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)

	result := SignatureInfo{Signers: executableSigners(path16)}
	if verifyErr == nil {
		result.Signed = true
		result.Valid = true
		return result, nil
	}
	if isNoSignatureError(verifyErr) {
		if verifyCatalog(path16) {
			result.Signed = true
			result.Valid = true
		}
		return result, nil
	}
	result.Signed = true
	return result, nil
}

func isNoSignatureError(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch uintptr(errno) {
	case uintptr(windows.TRUST_E_NOSIGNATURE),
		uintptr(windows.TRUST_E_SUBJECT_FORM_UNKNOWN),
		uintptr(windows.TRUST_E_PROVIDER_UNKNOWN):
		return true
	}
	return false
}

// executableSigners reads the subjects of the certificates embedded in the PE
// signature. It is best effort: any failure yields no names.
func executableSigners(path16 *uint16) []string {
	var encoding, contentType, formatType uint32
	var store, msg windows.Handle
	err := windows.CryptQueryObject(
		windows.CERT_QUERY_OBJECT_FILE,
		unsafe.Pointer(path16),
		windows.CERT_QUERY_CONTENT_FLAG_PKCS7_SIGNED_EMBED,
		windows.CERT_QUERY_FORMAT_FLAG_BINARY,
		0,
		&encoding, &contentType, &formatType, &store, &msg, nil,
	)
	if err != nil {
		return nil
	}
	if store != 0 {
		defer windows.CertCloseStore(store, 0)
	}
	if msg != 0 {
		defer procMsgClose.Call(uintptr(msg))
	}
	var names []string
	var prev *windows.CertContext
	for {
		cert, err := windows.CertEnumCertificatesInStore(store, prev)
		if err != nil || cert == nil {
			break
		}
		prev = cert
		size := windows.CertGetNameString(cert, windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, nil, nil, 0)
		if size <= 1 {
			continue
		}
		buf := make([]uint16, size)
		if windows.CertGetNameString(cert, windows.CERT_NAME_SIMPLE_DISPLAY_TYPE, 0, nil, &buf[0], size) > 1 {
			if name := windows.UTF16ToString(buf); name != "" {
				names = append(names, name)
			}
		}
	}
	return names
}
