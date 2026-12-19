package web

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"syscall"
)

var resumeID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

func resumeCommand(home, dir, id string, noDaemon bool) (*exec.Cmd, error) {
	if !resumeID.MatchString(id) {
		return nil, errors.New("无效的会话 ID")
	}
	if !filepath.IsAbs(dir) {
		return nil, errors.New("会话缺少绝对工作目录")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return nil, errors.New("会话工作目录不存在或无法访问：" + dir)
	}
	shell, err := exec.LookPath("pwsh.exe")
	if err != nil {
		return nil, errors.New("未找到 PowerShell 7，请检查 PATH")
	}
	// Start-Process gives the interactive shell its own console and keyboard handles.
	const start = `Start-Process -FilePath (Join-Path $PSHOME 'pwsh.exe') -WorkingDirectory $env:CODEX_RESUME_DIR -ErrorAction Stop`
	args := `-NoLogo -NoExit -Command Set-Location -LiteralPath $env:CODEX_RESUME_DIR -ErrorAction Stop; codex resume `
	if noDaemon {
		args += "--no-daemon "
	}
	cmd := exec.Command(shell, "-NoProfile", "-NonInteractive", "-Command", start+" -ArgumentList '"+args+id+"'")
	cmd.Env = append(os.Environ(), "CODEX_HOME="+home, "CODEX_RESUME_DIR="+dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd, nil
}

func launchResume(home, dir, id string, noDaemon bool) error {
	cmd, err := resumeCommand(home, dir, id, noDaemon)
	if err != nil {
		return err
	}
	if err = cmd.Run(); err != nil {
		return errors.New("无法启动 PowerShell 7，请检查会话目录和终端配置")
	}
	return nil
}
