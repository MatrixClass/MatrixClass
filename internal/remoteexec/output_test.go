//go:build windows || linux || darwin

package remoteexec

import (
	"encoding/json"
	"strings"
	"testing"
)

func collectText(t *testing.T, limit int, chunks ...string) string {
	t.Helper()
	var text strings.Builder
	writer := newOutputWriter("stdout", "test", limit, func(output CommandOutput) {
		data, err := json.Marshal(output)
		if err != nil {
			t.Fatal(err)
		}
		var received CommandOutput
		if err := json.Unmarshal(data, &received); err != nil {
			t.Fatal(err)
		}
		text.WriteString(received.Data)
	})
	for _, chunk := range chunks {
		_, _ = writer.Write([]byte(chunk))
	}
	writer.Flush()
	return text.String()
}

func TestOutputUnicodeBoundaries(t *testing.T) {
	prefix := strings.Repeat("a", maxPendingLine-1)
	if got := collectText(t, maxPendingLine+100, prefix+"\xe4", "\xb8\xad文🙂\r\n"); got != prefix+"中文🙂\r\n" {
		t.Fatalf("split UTF-8: %q", got[len(prefix):])
	}
	if got := collectText(t, 5, "中文\n", "ab"); got != "中" {
		t.Fatalf("limit: %q", got)
	}
}
