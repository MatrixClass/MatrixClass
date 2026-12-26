package teacher

import (
	"os"
	"path/filepath"
	"testing"

	"nexlab/internal/core"
)

func TestRosterFromFileReadsXLSXAndRefusesXLS(t *testing.T) {
	dir := t.TempDir()
	xlsx := filepath.Join(dir, "名单.xlsx")
	if err := os.WriteFile(xlsx, core.RosterTemplateXLSX(), 0o644); err != nil {
		t.Fatal(err)
	}
	text, err := rosterFromFile(xlsx)
	if err != nil {
		t.Fatalf("rosterFromFile(xlsx): %v", err)
	}
	if text != "20260101,张三,计算机1班" {
		t.Fatalf("xlsx roster text = %q", text)
	}
	entries := core.ParseRoster(text)
	if len(entries) != 1 || entries[0].Name != "张三" {
		t.Fatalf("parsed = %+v", entries)
	}

	xls := filepath.Join(dir, "旧.xls")
	if err := os.WriteFile(xls, []byte("whatever"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := rosterFromFile(xls); err == nil {
		t.Fatal(".xls must be refused with a save-as-.xlsx hint")
	}

	txt := filepath.Join(dir, "名单.txt")
	if err := os.WriteFile(txt, []byte("20260102,李四,计算机2班\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, err := rosterFromFile(txt); err != nil || text != "20260102,李四,计算机2班" {
		t.Fatalf("txt roster = %q, %v", text, err)
	}
}
