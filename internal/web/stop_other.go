//go:build !windows

package web

import (
	"context"
	"errors"
)

func stopCodex(context.Context) (map[string]int, error) {
	return nil, errors.New("结束 Codex 进程仅支持 Windows")
}
