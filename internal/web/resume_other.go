//go:build !windows

package web

import "errors"

func launchResume(home, dir, id string) error {
	return errors.New("直达仅支持 Windows，请复制恢复命令")
}
