package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResumeCommand(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "resume-marker"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	id := "01a2896b-e89c-71d2-a51d-b8ce50b8d65e"
	for _, bad := range []string{"", "-x", "a;exit", "a\nb"} {
		if _, err := resumeCommand(dir, dir, bad); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := resumeCommand(dir, filepath.Join(dir, "missing"), id); err == nil {
		t.Fatal("missing directory accepted")
	}
	cmd, err := resumeCommand(dir, dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if !cmd.SysProcAttr.HideWindow || !strings.HasSuffix(strings.Join(cmd.Args, " "), "codex resume "+id+"'") {
		t.Fatal(cmd.Args)
	}
	// Check the PowerShell arguments without opening a window or resuming a real session.
	last := len(cmd.Args) - 1
	cmd.Args[last] = `function Start-Process($FilePath,$WorkingDirectory,$ArgumentList) {
		if ($WorkingDirectory -ne $env:CODEX_HOME -or $FilePath -notlike '*pwsh.exe') { exit 1 }
		function codex {
			if (!(Test-Path -LiteralPath './resume-marker')) { exit 2 }
			Write-Output "$args"
		}
		Invoke-Expression ($ArgumentList -split '-Command ',2)[1]
	}; ` + cmd.Args[last]
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "resume "+id {
		t.Fatalf("%v: %s", err, out)
	}
}
