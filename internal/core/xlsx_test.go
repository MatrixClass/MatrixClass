package core

import (
	"testing"
)

func TestRosterTemplateRoundTrip(t *testing.T) {
	data := RosterTemplateXLSX()
	if len(data) == 0 {
		t.Fatal("template is empty")
	}
	rows, err := ReadXLSX(data)
	if err != nil {
		t.Fatalf("ReadXLSX(template): %v", err)
	}
	if len(rows) != 2 || len(rows[0]) != 3 || rows[0][1] != "姓名" {
		t.Fatalf("template rows = %v", rows)
	}
	entries := RosterFromRows(rows)
	if len(entries) != 1 || entries[0] != (RosterEntry{StudentNo: "20260101", Name: "张三", ClassName: "计算机1班"}) {
		t.Fatalf("template roster = %+v", entries)
	}
	if got := RosterText(entries); got != "20260101,张三,计算机1班" {
		t.Fatalf("RosterText = %q", got)
	}
}

func TestReadXLSXSkipsHeaderAndBlankRows(t *testing.T) {
	data, err := WriteXLSX([][]string{
		{"学号", "姓名", "班级"},
		{"20260102", "李四", ""},
		{},
		{"", "王五", "计算机2班"},
	})
	if err != nil {
		t.Fatalf("WriteXLSX: %v", err)
	}
	rows, err := ReadXLSX(data)
	if err != nil {
		t.Fatalf("ReadXLSX: %v", err)
	}
	entries := RosterFromRows(rows)
	if len(entries) != 2 || entries[0].Name != "李四" || entries[1].ClassName != "计算机2班" {
		t.Fatalf("entries = %+v", entries)
	}
	if _, err := ReadXLSX([]byte("not a zip")); err == nil {
		t.Fatal("garbage must not parse as xlsx")
	}
}
