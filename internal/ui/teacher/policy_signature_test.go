package teacher

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"nexlab/internal/store"
)

func TestWhitelistSignatureToggleSendsAndPersists(t *testing.T) {
	app, tr, _, ctrl := newTestTeacherApp()
	app.policyMode = "whitelist"
	app.allowedAppsInput = `C:\Program Files\Office\WINWORD.EXE, notepad.exe`
	app.verifySignatures = true
	app.ApplyClassroomPolicy()

	sent := lastSentPolicy(t, tr, 1)
	if !sent.VerifySignatures {
		t.Fatalf("expected verify_signatures in sent rule: %+v", sent)
	}
	if len(sent.AllowedApps) != 2 {
		t.Fatalf("expected path and name entries, got %v", sent.AllowedApps)
	}
	assertNoLocalPolicy(t, ctrl)

	db, err := store.Open(filepath.Join(t.TempDir(), "teacher.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	persist := New(Options{Store: db})
	defer persist.Close()
	persist.verifySignatures = true
	if err := persist.savePersistedSettings(); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	reopened := New(Options{Store: db})
	defer reopened.Close()
	if !reopened.verifySignatures {
		t.Fatal("verify_signatures not restored from store")
	}
}

func TestWhitelistSignatureCheckboxInPolicyEditor(t *testing.T) {
	app, _, _, _ := newTestTeacherApp()
	app.policyMode = "whitelist"
	tester := ui.NewTester(app.View, 1280, 820)
	tester.Frame()
	if err := tester.Click("管控策略"); err != nil {
		t.Fatalf("open policy editor: %v", err)
	}
	tester.Frame()
	label := "白名单程序须有有效数字签名（Windows，防改名/替换绕过）"
	if err := tester.Click(label); err != nil {
		t.Fatalf("click signature checkbox: %v", err)
	}
	tester.Frame()
	if !app.verifySignatures {
		t.Fatal("signature checkbox did not toggle")
	}
}
