// Package exitpass stores and verifies the student client exit password.
//
// New passwords are stored as salted PBKDF2-HMAC-SHA256 hashes. Legacy
// unsalted SHA-256 hex values are still accepted so existing installations can
// verify and transparently upgrade without locking teachers out.
package exitpass

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	prefix     = "pbkdf2-sha256"
	iterations = 120000
	saltBytes  = 16
	keyBytes   = 32
)

// ErrInvalidHash reports that a stored value is neither a supported salted
// hash nor a legacy SHA-256 digest.
var ErrInvalidHash = errors.New("invalid exit password hash")

// Store reads and writes the exit password hash. Primary is the protected
// location (ProgramData on Windows); Legacy is the old user-writable file kept
// as a read/compatibility fallback until migration succeeds.
type Store struct {
	Primary string
	Legacy  string
}

// New returns a store rooted at primary and legacy. Empty paths disable the
// corresponding location.
func New(primary, legacy string) *Store {
	return &Store{Primary: primary, Legacy: legacy}
}

// HashPassword returns a salted PBKDF2-HMAC-SHA256 hash for raw.
func HashPassword(raw string) (string, error) {
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, raw, salt, iterations, keyBytes)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s$%d$%s$%s", prefix, iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// IsSecureHash reports whether stored is a salted PBKDF2 hash produced by
// HashPassword.
func IsSecureHash(stored string) bool {
	_, _, _, ok := parseSecureHash(stored)
	return ok
}

// IsSupportedHash reports whether stored is a salted hash or a legacy SHA-256
// hex digest.
func IsSupportedHash(stored string) bool {
	if IsSecureHash(stored) {
		return true
	}
	_, ok := parseLegacyHash(strings.TrimSpace(stored))
	return ok
}

func parseLegacyHash(stored string) ([]byte, bool) {
	if len(stored) != sha256.Size*2 {
		return nil, false
	}
	b, err := hex.DecodeString(stored)
	if err != nil || len(b) != sha256.Size {
		return nil, false
	}
	return b, true
}

func parseSecureHash(stored string) (salt []byte, want []byte, iters int, ok bool) {
	parts := strings.Split(strings.TrimSpace(stored), "$")
	if len(parts) != 4 || parts[0] != prefix {
		return nil, nil, 0, false
	}
	// Refuse absurd work factors from a tampered file.
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 10000 || iterations > 2000000 {
		return nil, nil, 0, false
	}
	salt, err = base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return nil, nil, 0, false
	}
	want, err = base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil || len(want) < 16 || len(want) > 64 {
		return nil, nil, 0, false
	}
	return salt, want, iterations, true
}

// Verify checks raw against stored. legacy is true when stored was an old
// unsalted SHA-256 digest that should be upgraded after a successful match.
func Verify(stored, raw string) (ok bool, legacy bool) {
	stored = strings.TrimSpace(stored)
	if stored == "" {
		return false, false
	}
	if legacyDigest, isLegacy := parseLegacyHash(stored); isLegacy {
		sum := sha256.Sum256([]byte(raw))
		return subtle.ConstantTimeCompare(sum[:], legacyDigest) == 1, true
	}
	ok = verifySecure(stored, raw)
	return ok, false
}

func verifySecure(stored, raw string) bool {
	salt, want, iters, ok := parseSecureHash(stored)
	if !ok {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, raw, salt, iters, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// Load returns the active hash. Primary wins whenever it exists; a missing
// primary falls back to Legacy so older installations keep working. Errors
// other than not-exist (for example permission denied or a corrupt primary)
// are returned instead of silently trusting the legacy file.
func (s *Store) Load() (hash string, fromLegacy bool, err error) {
	if s.Primary != "" {
		b, readErr := os.ReadFile(s.Primary)
		if readErr == nil {
			h := strings.TrimSpace(string(b))
			if !IsSupportedHash(h) {
				return "", false, ErrInvalidHash
			}
			return h, false, nil
		}
		if !os.IsNotExist(readErr) {
			return "", false, readErr
		}
	}
	if s.Legacy != "" && s.Legacy != s.Primary {
		b, readErr := os.ReadFile(s.Legacy)
		if readErr == nil {
			h := strings.TrimSpace(string(b))
			if !IsSupportedHash(h) {
				return "", false, ErrInvalidHash
			}
			return h, true, nil
		}
		if !os.IsNotExist(readErr) {
			return "", false, readErr
		}
	}
	return "", false, nil
}

// SavePassword hashes raw with a fresh salt and stores it, elevating on
// Windows when the protected location requires administrator rights.
func (s *Store) SavePassword(raw string) error {
	hash, err := HashPassword(raw)
	if err != nil {
		return err
	}
	return s.SaveHash(hash)
}

// SaveHash stores an already encoded hash in the protected location. When the
// direct write is denied it asks for elevation on Windows; other errors are
// returned immediately.
func (s *Store) SaveHash(hash string) error {
	hash = strings.TrimSpace(hash)
	if !IsSecureHash(hash) {
		return ErrInvalidHash
	}
	if s.Primary == "" {
		return s.SaveDirect(hash)
	}
	err := s.SaveDirect(hash)
	if err == nil {
		return nil
	}
	if elevateErr, attempted := elevateSaveHash(hash); attempted {
		if elevateErr != nil {
			return fmt.Errorf("保存到受保护位置失败: %w", elevateErr)
		}
		// Re-verify that the elevated helper actually produced a readable file.
		if h, _, loadErr := s.Load(); loadErr == nil && h == hash {
			if s.Legacy != "" && s.Legacy != s.Primary {
				_ = os.Remove(s.Legacy)
			}
			return nil
		}
		return fmt.Errorf("管理员写入退出密码后校验失败: %v", err)
	}
	return err
}

// SaveDirect writes hash without requesting elevation. Elevated helper
// processes call this after the user has already approved UAC.
func (s *Store) SaveDirect(hash string) error {
	hash = strings.TrimSpace(hash)
	if !IsSupportedHash(hash) {
		return ErrInvalidHash
	}
	if s.Primary == "" {
		if s.Legacy == "" {
			return errors.New("exit password path is not configured")
		}
		if err := os.MkdirAll(filepath.Dir(s.Legacy), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(s.Legacy, []byte(hash+"\n"), 0o600); err != nil {
			return err
		}
		return nil
	}
	dir := filepath.Dir(s.Primary)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := hardenPath(dir, true); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".student-exit-password-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil && isWindows() {
		// Chmod is a no-op on Windows; ACL hardening below controls access.
		_ = err
	}
	if _, err := tmp.WriteString(hash + "\n"); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := hardenPath(tmpName, false); err != nil {
		return err
	}
	if err := replaceFile(tmpName, s.Primary); err != nil {
		return err
	}
	cleanup = false
	if s.Legacy != "" && s.Legacy != s.Primary {
		_ = os.Remove(s.Legacy)
	}
	return nil
}

// Clear removes the stored password. On Windows, if the protected file cannot
// be removed directly, it asks for elevation.
func (s *Store) Clear() error {
	err := s.ClearDirect()
	if err == nil {
		return nil
	}
	if elevateErr, attempted := elevateClearPassword(); attempted {
		if elevateErr != nil {
			return elevateErr
		}
		return nil
	}
	return err
}

// ClearDirect removes the password files without elevation.
func (s *Store) ClearDirect() error {
	var firstErr error
	if s.Primary != "" {
		if err := os.Remove(s.Primary); err != nil && !os.IsNotExist(err) {
			firstErr = err
		}
	}
	if s.Legacy != "" && s.Legacy != s.Primary {
		if err := os.Remove(s.Legacy); err != nil && !os.IsNotExist(err) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// MigrateLegacy copies a legacy password file into Primary when possible. It
// never elevates or deletes the legacy file on failure, so callers can run it
// best-effort at startup.
func (s *Store) MigrateLegacy() error {
	if s.Primary == "" || s.Legacy == "" || s.Legacy == s.Primary {
		return nil
	}
	if _, err := os.Stat(s.Primary); err == nil {
		return nil
	}
	b, err := os.ReadFile(s.Legacy)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	h := strings.TrimSpace(string(b))
	if !IsSupportedHash(h) {
		return ErrInvalidHash
	}
	// Preserve the existing value as-is; UpgradeLegacy will replace an old
	// SHA-256 digest with a salted one after the next successful verification.
	if err := s.SaveDirect(h); err != nil {
		if svcErr := serviceSaveHash(h); svcErr != nil {
			return err
		}
		if s.Legacy != "" && s.Legacy != s.Primary {
			_ = os.Remove(s.Legacy)
		}
	}
	return nil
}

// UpgradeLegacy replaces a legacy SHA-256 digest with a salted hash after the
// caller verified raw. It writes directly; when that is denied it asks the
// student service (no UAC prompt). If neither is permitted the old value
// remains usable. It reports whether an upgrade was written and returns the
// new hash.
func (s *Store) UpgradeLegacy(raw string) (string, bool) {
	newHash, err := HashPassword(raw)
	if err != nil {
		return "", false
	}
	if err := s.SaveDirect(newHash); err != nil {
		if svcErr := serviceSaveHash(newHash); svcErr != nil {
			return "", false
		}
		if s.Legacy != "" && s.Legacy != s.Primary {
			_ = os.Remove(s.Legacy)
		}
	}
	return newHash, true
}

// Paths returns the primary and legacy paths for diagnostics and tests.
func (s *Store) Paths() (primary, legacy string) { return s.Primary, s.Legacy }
