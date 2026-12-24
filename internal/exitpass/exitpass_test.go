package exitpass

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHashPasswordUsesSaltedPBKDF2AndVerifies(t *testing.T) {
	hash1, err := HashPassword("secret-123")
	if err != nil {
		t.Fatal(err)
	}
	hash2, err := HashPassword("secret-123")
	if err != nil {
		t.Fatal(err)
	}
	if !IsSecureHash(hash1) || !strings.HasPrefix(hash1, "pbkdf2-sha256$") {
		t.Fatalf("unexpected hash format: %q", hash1)
	}
	if hash1 == hash2 {
		t.Fatal("hashes must use distinct random salts")
	}
	if strings.Contains(hash1, "secret-123") {
		t.Fatal("hash must not contain the plaintext password")
	}
	if ok, legacy := Verify(hash1, "secret-123"); !ok || legacy {
		t.Fatalf("correct password rejected: ok=%v legacy=%v", ok, legacy)
	}
	if ok, _ := Verify(hash1, "wrong"); ok {
		t.Fatal("wrong password accepted")
	}
}

func TestVerifyAcceptsLegacySHA256(t *testing.T) {
	sum := sha256.Sum256([]byte("old-pass"))
	legacy := hex.EncodeToString(sum[:])
	if ok, isLegacy := Verify(legacy, "old-pass"); !ok || !isLegacy {
		t.Fatalf("legacy password rejected: ok=%v legacy=%v", ok, isLegacy)
	}
	if ok, _ := Verify(legacy, "wrong"); ok {
		t.Fatal("wrong legacy password accepted")
	}
}

func TestStoreFallsBackToLegacyAndMigrates(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(dir, "ProgramData", "MatrixClass", "student-exit-password")
	legacy := filepath.Join(dir, "userdata", "student-exit-password.sha256")
	if err := os.MkdirAll(filepath.Dir(legacy), 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("legacy-pass"))
	if err := os.WriteFile(legacy, []byte(hex.EncodeToString(sum[:])+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := New(primary, legacy)
	hash, fromLegacy, err := store.Load()
	if err != nil || !fromLegacy || !IsSupportedHash(hash) {
		t.Fatalf("legacy load: hash=%q fromLegacy=%v err=%v", hash, fromLegacy, err)
	}
	if err := store.MigrateLegacy(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy file should be removed after migration: %v", err)
	}
	if _, fromLegacy, err = store.Load(); err != nil || fromLegacy {
		t.Fatalf("after migration: fromLegacy=%v err=%v", fromLegacy, err)
	}
	if ok, legacyMatch := Verify(hash, "legacy-pass"); !ok || !legacyMatch {
		t.Fatal("migrated value should still verify")
	}
}

func TestStoreCorruptPrimaryDoesNotFallBackToLegacy(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(dir, "secure", "student-exit-password")
	legacy := filepath.Join(dir, "legacy.sha256")
	if err := os.MkdirAll(filepath.Dir(primary), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(primary, []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	legacyHash, _ := HashPassword("old-pass")
	if err := os.WriteFile(legacy, []byte(legacyHash+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := New(primary, legacy).Load(); err == nil {
		t.Fatal("corrupt primary must fail closed instead of trusting legacy")
	}
}

func TestStoreSaveAndClear(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(dir, "secure", "student-exit-password")
	legacy := filepath.Join(dir, "legacy.sha256")
	store := New(primary, legacy)
	if err := store.SavePassword("new-pass"); err != nil {
		t.Fatal(err)
	}
	hash, fromLegacy, err := store.Load()
	if err != nil || fromLegacy || !IsSecureHash(hash) {
		t.Fatalf("save: hash=%q fromLegacy=%v err=%v", hash, fromLegacy, err)
	}
	if ok, _ := Verify(hash, "new-pass"); !ok {
		t.Fatal("saved password does not verify")
	}
	if err := store.Clear(); err != nil {
		t.Fatal(err)
	}
	if hash, fromLegacy, err := store.Load(); err != nil || hash != "" || fromLegacy {
		t.Fatalf("after clear: hash=%q fromLegacy=%v err=%v", hash, fromLegacy, err)
	}
}
