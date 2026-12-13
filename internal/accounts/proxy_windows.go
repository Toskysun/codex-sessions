package accounts

import (
	"errors"
	"net/url"

	"golang.org/x/sys/windows/registry"
)

// Explorer-started desktop apps do not inherit a terminal's HTTPS_PROXY.
// Read Internet Options at request time so changing a proxy takes effect.
func systemUsageProxy(target *url.URL) (*url.URL, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("无法读取 Windows 系统代理")
	}
	defer key.Close()
	on, _, err := key.GetIntegerValue("ProxyEnable")
	if errors.Is(err, registry.ErrNotExist) || (err == nil && on == 0) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("无法读取 Windows 系统代理状态")
	}
	server, _, err := key.GetStringValue("ProxyServer")
	if err != nil {
		return nil, errors.New("无法读取 Windows 系统代理地址")
	}
	bypass, _, err := key.GetStringValue("ProxyOverride")
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return nil, errors.New("无法读取 Windows 代理例外")
	}
	return windowsUsageProxy(target, server, bypass)
}
