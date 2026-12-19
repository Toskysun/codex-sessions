package web

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os/exec"
	"syscall"
	"time"
)

//go:embed stop.ps1
var stopScript string

func stopCodex(ctx context.Context) (map[string]int, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pwsh.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", stopScript+"\nStop-SharedCodex -Apply")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	var result map[string]int
	if err != nil || json.Unmarshal(out, &result) != nil {
		return nil, errors.New("无法确认进程结束结果，请检查 PowerShell 7 和任务管理器")
	}
	return result, nil
}
