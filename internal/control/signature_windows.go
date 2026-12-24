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
)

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
