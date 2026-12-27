package teacher

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"

	"nexlab/internal/core"
)

func TestRosterFromFileReadsXLSXAndRefusesXLS(t *testing.T) {
	dir := t.TempDir()
	xlsx := filepath.Join(dir, "名单.xlsx")
	data, err := core.WriteXLSX([][]string{
		{"学号", "姓名", "班级"},
		{"20260101", "张三", "计算机1班"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(xlsx, data, 0o644); err != nil {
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

	// Notepad on a Chinese Windows writes GBK; Excel's UTF-8 CSV starts with a BOM.
	gbk, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte("20260103,王五,计算机3班\r\n"))
	if err != nil {
		t.Fatalf("encode GBK: %v", err)
	}
	gbkFile := filepath.Join(dir, "记事本名单.txt")
	if err := os.WriteFile(gbkFile, gbk, 0o644); err != nil {
		t.Fatal(err)
	}
	if text, err := rosterFromFile(gbkFile); err != nil || text != "20260103,王五,计算机3班" {
		t.Fatalf("GBK txt roster = %q, %v", text, err)
	}
	bomFile := filepath.Join(dir, "csv名单.csv")
	if err := os.WriteFile(bomFile, []byte("\xef\xbb\xbf20260104,赵六,计算机4班\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, err := rosterFromFile(bomFile); err != nil || text != "20260104,赵六,计算机4班" {
		t.Fatalf("BOM csv roster = %q, %v", text, err)
	}
}
