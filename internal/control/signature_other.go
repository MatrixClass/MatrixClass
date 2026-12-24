//go:build !windows

package control

// verifyExecutable has no Authenticode equivalent on this platform; callers
// fall back to path-only matching when they see ErrSignatureUnsupported.
func verifyExecutable(string) (SignatureInfo, error) {
	return SignatureInfo{}, ErrSignatureUnsupported
}
