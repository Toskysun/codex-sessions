//go:build !windows

package accounts

import (
	"errors"
	"os"
)

func protect([]byte) ([]byte, error) {
	return nil, errors.New("账号加密管理目前仅支持 Windows")
}
func unprotect([]byte) ([]byte, error) {
	return nil, errors.New("账号加密管理目前仅支持 Windows")
}
func lockFile(*os.File) (func(), error) { return func() {}, nil }
