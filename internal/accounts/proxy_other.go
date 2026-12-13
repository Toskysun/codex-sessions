//go:build !windows

package accounts

import "net/url"

func systemUsageProxy(*url.URL) (*url.URL, error) { return nil, nil }
