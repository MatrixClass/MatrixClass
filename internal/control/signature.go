package control

import "errors"

// SignatureInfo describes the Authenticode state of an executable.
type SignatureInfo struct {
	// Signed is true when the file carries a signature (valid or not).
	Signed bool `json:"signed"`
	// Valid is true only when the whole chain validates.
	Valid bool `json:"valid"`
	// Signers holds the certificate subjects found in the embedded signature,
	// for display in violation records.
	Signers []string `json:"signers,omitempty"`
}

// ErrSignatureUnsupported is returned on platforms without Authenticode.
// Callers fall back to path-only matching instead of blocking everything.
var ErrSignatureUnsupported = errors.New("control: executable signature check is not supported on this platform")

// SignatureVerifier checks an executable. The platform implementation is
// verifyExecutable; tests inject their own through PolicyOptions.
type SignatureVerifier func(path string) (SignatureInfo, error)
