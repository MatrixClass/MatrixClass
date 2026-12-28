package updatepkg

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
)

// ErrBadProxy is returned for an address that is not a usable http/https/socks5 proxy.
var ErrBadProxy = errors.New("请输入正确的代理地址，如 http://127.0.0.1:7890 或 socks5://用户:密码@127.0.0.1:10808")

// proxyClient holds the client update traffic uses when a dedicated proxy is
// configured; nil falls back to http.DefaultClient (direct / system proxy).
var proxyClient atomic.Pointer[http.Client]

// NormalizeProxy validates a dedicated update proxy address and returns it in
// canonical form. A bare host:port means http://; user[:pass]@ is allowed. "" clears the proxy.
func NormalizeProxy(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	parsed, err := url.Parse(raw)
	if err == nil {
		switch parsed.Scheme {
		case "http", "https", "socks5", "socks5h":
		default:
			err = ErrBadProxy
		}
	}
	if err != nil || parsed.Hostname() == "" || parsed.Port() == "" ||
		(parsed.User != nil && parsed.User.Username() == "") ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", ErrBadProxy
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

// SetProxy routes update checks and downloads through addr ("" = direct).
func SetProxy(addr string) error {
	normalized, err := NormalizeProxy(addr)
	if err != nil {
		return err
	}
	if normalized == "" {
		proxyClient.Store(nil)
		return nil
	}
	target, err := url.Parse(normalized)
	if err != nil {
		return ErrBadProxy
	}
	transport := &http.Transport{}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	}
	transport.Proxy = http.ProxyURL(target)
	proxyClient.Store(&http.Client{Transport: transport})
	return nil
}

// HTTPClient is the client for update checks and downloads: proxied when a
// dedicated proxy is configured, otherwise http.DefaultClient.
func HTTPClient() *http.Client {
	if client := proxyClient.Load(); client != nil {
		return client
	}
	return http.DefaultClient
}
