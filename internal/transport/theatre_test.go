package transport

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"nexlab/internal/protocol"
)

func TestTheatreSessionRange(t *testing.T) {
	left, right := net.Pipe()
	teacher, err := NewSmuxSession(left, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer teacher.Close()
	student, err := NewSmuxSession(right, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer student.Close()
	go func() {
		for {
			kind, stream, err := teacher.AcceptStream()
			if err != nil {
				return
			}
			if kind != protocol.StreamMedia {
				stream.Close()
				return
			}
			go ServeTheatreStream(stream, func(w http.ResponseWriter, req *http.Request) {
				http.ServeContent(w, req, "demo.mp4", time.Time{}, bytes.NewReader([]byte("0123456789")))
			})
		}
	}()
	url, closeRelay, err := StartTheatreRelay(student)
	if err != nil {
		t.Fatal(err)
	}
	defer closeRelay()
	client := http.Client{Timeout: 4 * time.Second}
	for _, method := range []string{"HEAD", "GET"} {
		req, err := http.NewRequest(method, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Range", "bytes=3-6")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != 206 || resp.Header.Get("Content-Range") != "bytes 3-6/10" || (method == "GET" && string(body) != "3456") {
			t.Fatalf("%s: %v %s %q", method, err, resp.Status, body)
		}
	}
}
