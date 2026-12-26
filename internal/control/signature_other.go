//go:build !windows

package control

// verifyExecutable has no Authenticode equivalent on this platform; callers
// fall back to path-only matching when they see ErrSignatureUnsupported.
func verifyExecutable(string) (SignatureInfo, error) {
	return SignatureInfo{}, ErrSignatureUnsupported
}

// fileChangeTime has no meaning here: the cache key is size+mtime only.
func fileChangeTime(string) int64 { return 0 }
