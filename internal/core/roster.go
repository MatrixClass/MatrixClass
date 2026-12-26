package core

import "strings"

// RosterEntry is one student of the teacher's imported class roster. The
// teacher pushes the roster with the check-in start message so the student
// picks themselves instead of typing a name.
type RosterEntry struct {
	StudentNo string `json:"student_no"`
	Name      string `json:"name"`
	ClassName string `json:"class_name"`
}

// ParseRoster reads one student per line: 学号,姓名,班级. 学号 and 班级 may be
// omitted (",张三" or "张三"); blank lines and # comments are skipped.
func ParseRoster(text string) []RosterEntry {
	var out []RosterEntry
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.ReplaceAll(line, "\r", ""))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.NewReplacer("，", ",", "\t", ",").Replace(line)
		parts := strings.Split(line, ",")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		var e RosterEntry
		switch {
		case len(parts) >= 3:
			e.StudentNo, e.Name, e.ClassName = parts[0], parts[1], strings.Join(parts[2:], ",")
		case len(parts) == 2 && parts[0] == "":
			e.Name, e.ClassName = parts[1], ""
		case len(parts) == 2:
			e.StudentNo, e.Name = parts[0], parts[1]
		default:
			e.Name = parts[0]
		}
		if e.Name == "" {
			continue
		}
		out = append(out, e)
	}
	return out
}

// ClassRoster is one saved class: its name and its roster text (one student per
// line, 学号,姓名,班级).
type ClassRoster struct {
	Name   string `json:"name"`
	Roster string `json:"roster"`
}

// ClassBook holds the teacher's classes and the name of the active one; check-in
// only ever uses the active class.
type ClassBook struct {
	Active  string        `json:"active"`
	Classes []ClassRoster `json:"classes"`
}
