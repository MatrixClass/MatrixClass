package updates

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"
)

func historyPath(role string) string {
	root, err := os.UserConfigDir()
	if err != nil || role != "teacher" && role != "student" {
		return ""
	}
	return filepath.Join(root, "MatrixClass", "update-history-"+role+".json")
}

func readHistory(role string) []string {
	file, err := os.Open(historyPath(role))
	if err != nil {
		return nil
	}
	defer file.Close()
	var lines []string
	if json.NewDecoder(io.LimitReader(file, 16384)).Decode(&lines) != nil {
		return nil
	}
	return lines[:min(5, len(lines))]
}

func (checker *Checker) record(role, tag, event string) {
	line := time.Now().Format("2006-01-02 15:04") + "   ·   " + tag + "   ·   " + event
	checker.mu.Lock()
	lines := append([]string{line}, checker.history...)
	checker.history = lines[:min(5, len(lines))]
	lines = checker.history
	checker.mu.Unlock()
	path := historyPath(role)
	if path == "" || os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".history-*")
	if err != nil {
		return
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(lines)
	if file.Close() == nil && err == nil {
		os.Rename(file.Name(), path)
	}
}
