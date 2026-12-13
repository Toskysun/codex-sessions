package accounts

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
)

func usageTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = func(req *http.Request) (*url.URL, error) {
		host := req.URL.Hostname()
		if proxyBypassed(host, os.Getenv("NO_PROXY")+","+os.Getenv("no_proxy")) {
			return nil, nil
		}
		if proxy, err := http.ProxyFromEnvironment(req); proxy != nil || err != nil {
			return proxy, err
		}
		for _, key := range []string{"ALL_PROXY", "all_proxy"} {
			if value := strings.TrimSpace(os.Getenv(key)); value != "" {
				return parseUsageProxy(value)
			}
		}
		return systemUsageProxy(req.URL)
	}
	return transport
}

func proxyBypassed(host, list string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	ip := net.ParseIP(host)
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || (ip != nil && ip.IsLoopback()) {
		return true
	}
	for _, rule := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ';' }) {
		rule = strings.ToLower(strings.TrimSpace(rule))
		if rule == "*" || (rule == "<local>" && !strings.Contains(host, ".")) {
			return true
		}
		if _, subnet, err := net.ParseCIDR(rule); err == nil && ip != nil && subnet.Contains(ip) {
			return true
		}
		if h, _, err := net.SplitHostPort(rule); err == nil {
			rule = h
		}
		if matched, _ := path.Match(rule, host); matched {
			return true
		}
		rule = strings.TrimPrefix(strings.TrimPrefix(rule, "*"), ".")
		if rule != "" && (host == rule || strings.HasSuffix(host, "."+rule)) {
			return true
		}
	}
	return false
}

func parseUsageProxy(value string) (*url.URL, error) {
	if !strings.Contains(value, "://") {
		value = "http://" + value
	}
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" {
		return nil, errors.New("代理地址无效，请检查网络代理设置")
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
		return u, nil
	default:
		return nil, errors.New("不支持此代理类型，请使用 HTTP 或 SOCKS5 代理")
	}
}

// Windows manual proxy formats, matching magpie's netproxy parser.
func windowsUsageProxy(target *url.URL, server, bypass string) (*url.URL, error) {
	if proxyBypassed(target.Hostname(), bypass) {
		return nil, nil
	}
	server = strings.TrimSpace(server)
	if server == "" {
		return nil, nil
	}
	if !strings.Contains(server, "=") {
		return parseUsageProxy(server)
	}
	entries := map[string]string{}
	for _, part := range strings.Split(server, ";") {
		if key, value, ok := strings.Cut(part, "="); ok {
			entries[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
		}
	}
	for _, key := range []string{target.Scheme, "http", "socks"} {
		if value := entries[key]; value != "" {
			if key == "socks" && !strings.Contains(value, "://") {
				value = "socks5://" + value
			}
			return parseUsageProxy(value)
		}
	}
	return nil, nil
}
