package core

import "testing"

func TestParseRoster(t *testing.T) {
	text := "20260101,张三,计算机1班\n" +
		"20260102，李四\r\n" +
		",王五,计算机2班\n" +
		"赵六\n" +
		"# 注释\n" +
		"\n" +
		"20260103, 钱七 , 网络班\n"
	got := ParseRoster(text)
	want := []RosterEntry{
		{StudentNo: "20260101", Name: "张三", ClassName: "计算机1班"},
		{StudentNo: "20260102", Name: "李四"},
		{Name: "王五", ClassName: "计算机2班"},
		{Name: "赵六"},
		{StudentNo: "20260103", Name: "钱七", ClassName: "网络班"},
	}
	if len(got) != len(want) {
		t.Fatalf("parsed %d entries, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if ParseRoster("  \n#x\n") != nil {
		t.Fatal("blank roster must parse to nil")
	}
}
