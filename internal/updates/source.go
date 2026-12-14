package updates

import (
	"errors"
	"net/url"
	"strings"
)

const (
	direct       = "GitHub 直连"
	custom       = "自定义镜像"
	downloadPage = "https://matrix.nexrin.cc/download"
	downloadHTML = downloadPage + ".html"
)

var mirrors = []string{"ghfast.top", "gh-proxy.com", "ghproxy.net"}

func sourceOptions(includeCustom bool) []string {
	options := []string{direct}
	for _, host := range mirrors {
		options = append(options, "镜像 · "+host)
	}
	if includeCustom {
		options = append(options, custom)
	}
	return options
}

type Source struct {
	mode    string
	address string
}

func NewSource(prefix string) Source {
	if prefix == "" {
		return Source{mode: direct}
	}
	for _, host := range mirrors {
		if strings.TrimSuffix(prefix, "/") == "https://"+host {
			return Source{mode: "镜像 · " + host}
		}
	}
	return Source{mode: custom, address: prefix}
}

func (source Source) Prefix() (string, error) {
	switch source.mode {
	case "", direct:
		return "", nil
	}
	for _, host := range mirrors {
		if source.mode == "镜像 · "+host {
			return "https://" + host + "/", nil
		}
	}
	address := strings.TrimSpace(source.address)
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || strings.ContainsAny(address, "?#\\ \r\n\t") {
		return "", errors.New("请输入不含账号、参数或片段的 HTTPS 镜像地址")
	}
	return strings.TrimRight(parsed.String(), "/") + "/", nil
}

func queryPrefix(prefix string) string {
	switch prefix {
	case "https://ghfast.top/", "https://ghproxy.net/":
		return ""
	default:
		return prefix
	}
}

func (release Release) downloadBase() string {
	return release.prefix + releasePage + "/download/" + release.Tag
}
