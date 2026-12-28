package updatepkg

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestNormalizeProxy(t *testing.T) {
	for raw, want := range map[string]string{
		"":                           "",
		"   ":                        "",
		"127.0.0.1:7890":             "http://127.0.0.1:7890",
		"http://127.0.0.1:7890":      "http://127.0.0.1:7890",
		"http://127.0.0.1:7890/":     "http://127.0.0.1:7890",
		"socks5://127.0.0.1:10808":   "socks5://127.0.0.1:10808",
		"socks5h://proxy.lan:1080":   "socks5h://proxy.lan:1080",
		"https://proxy.example:8443": "https://proxy.example:8443",
		"http://u:p@127.0.0.1:7890":  "http://u:p@127.0.0.1:7890",
		"u:p@127.0.0.1:7890":         "http://u:p@127.0.0.1:7890",
		"socks5://u@127.0.0.1:1080":  "socks5://u@127.0.0.1:1080",
	} {
		got, err := NormalizeProxy(raw)
		if err != nil || got != want {
			t.Fatalf("%q -> %q, %v (want %q)", raw, got, err, want)
		}
	}
	for _, raw := range []string{"ftp://127.0.0.1:21", "http://127.0.0.1", "http://:pw@127.0.0.1:8080", "http://u:p@127.0.0.1:8080/path", "http://127.0.0.1:7890/path", "http://127.0.0.1:7890/?a=1", "socks4://127.0.0.1:1080"} {
		if _, err := NormalizeProxy(raw); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
}

func TestSetProxySendsCredentials(t *testing.T) {
	var gotAuth string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Proxy-Authorization")
		io.WriteString(w, "ok")
	}))
	defer proxy.Close()
	defer SetProxy("")
	u, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("alice", "s3cret")
	if err := SetProxy(u.String()); err != nil {
		t.Fatal(err)
	}
	response, err := HTTPClient().Get("http://update.invalid/updates.json")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if want := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:s3cret")); gotAuth != want {
		t.Fatalf("Proxy-Authorization = %q, want %q", gotAuth, want)
	}
}

func TestSetProxyRoutesUpdateTraffic(t *testing.T) {
	var gotHost string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		io.WriteString(w, "ok")
	}))
	defer proxy.Close()
	defer SetProxy("")
	if HTTPClient() != http.DefaultClient {
		t.Fatal("no proxy configured but client already proxied")
	}
	if err := SetProxy("127.0.0.1:7890"); err != nil {
		t.Fatal(err)
	}
	if err := SetProxy(proxy.URL); err != nil {
		t.Fatal(err)
	}
	if HTTPClient() == http.DefaultClient {
		t.Fatal("proxy configured but client unchanged")
	}
	response, err := HTTPClient().Get("http://update.invalid/updates.json")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if gotHost != "update.invalid" {
		t.Fatalf("request did not go through the proxy: host=%q", gotHost)
	}
	if err := SetProxy(""); err != nil || HTTPClient() != http.DefaultClient {
		t.Fatalf("clearing proxy: %v", err)
	}
}
