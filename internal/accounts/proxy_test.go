package accounts

import (
	"net/http"
	"net/url"
	"testing"
)

func TestWindowsUsageProxyAndBypass(t *testing.T) {
	for _, tc := range []struct{ target, server, bypass, want string }{
		{"https://chatgpt.com", "127.0.0.1:7890", "", "http://127.0.0.1:7890"},
		{"https://auth.openai.com", "http=localhost:8080;https=localhost:7890", "", "http://localhost:7890"},
		{"https://chatgpt.com", "socks=localhost:1080", "", "socks5://localhost:1080"},
		{"https://auth.openai.com", "localhost:7890", "*.openai.com", ""},
		{"http://127.0.0.1:9000", "localhost:7890", "", ""},
		{"http://[::1]:9000", "localhost:7890", "", ""},
		{"https://internal", "localhost:7890", "<local>", ""},
		{"https://chatgpt.com", "localhost:7890", "chatgpt.com", ""},
		{"https://chatgpt.com", "localhost:7890", "badchatgpt.com", "http://localhost:7890"},
	} {
		target, _ := url.Parse(tc.target)
		proxy, err := windowsUsageProxy(target, tc.server, tc.bypass)
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if proxy != nil {
			got = proxy.String()
		}
		if got != tc.want {
			t.Errorf("%s: got %q want %q", tc.target, got, tc.want)
		}
	}
	if _, err := parseUsageProxy("file:///private"); err == nil {
		t.Fatal("invalid proxy accepted")
	}
}

func TestUsageProxyKeepsLoopbackLocalEvenWithAllProxy(t *testing.T) {
	t.Setenv("ALL_PROXY", "http://127.0.0.1:7890")
	request, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:1234/usage", nil)
	proxy, err := usageTransport().Proxy(request)
	if err != nil || proxy != nil {
		t.Fatal("local request was proxied", proxy, err)
	}
}
