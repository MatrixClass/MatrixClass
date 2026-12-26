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

func TestRosterFromRowsFollowsTheHeaderColumns(t *testing.T) {
	cases := []struct {
		name string
		rows [][]string
	}{
		{"extra 序号 column", [][]string{
			{"序号", "学号", "姓名", "班级"},
			{"1", "20260101", "张三", "计算机1班"},
		}},
		{"name column first", [][]string{
			{"姓名", "学号", "班级"},
			{"张三", "20260101", "计算机1班"},
		}},
		{"name and class only", [][]string{
			{"姓名", "班级"},
			{"张三", "计算机1班"},
		}},
	}
	for _, tc := range cases {
		got := RosterFromRows(tc.rows)
		if len(got) != 1 || got[0].Name != "张三" || got[0].ClassName != "计算机1班" {
			t.Fatalf("%s: %+v", tc.name, got)
		}
		if tc.name != "name and class only" && got[0].StudentNo != "20260101" {
			t.Fatalf("%s: student no = %q", tc.name, got[0].StudentNo)
		}
		if tc.name == "name and class only" && got[0].StudentNo != "" {
			t.Fatalf("%s: student no = %q, want empty", tc.name, got[0].StudentNo)
		}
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
