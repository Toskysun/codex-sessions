package web

import (
	"os/exec"
	"testing"
)

func TestIndependentProcessTree(t *testing.T) {
	// Load only the classification function. Never enumerate or stop live processes.
	code := stopScript + `
 $tree = @{
   1 = @{Name='codex.exe'; CommandLine='codex resume "--no-daemon" abc'; ParentProcessId=0}
   2 = @{Name='pwsh.exe'; ParentProcessId=1}
   3 = @{Name='codex.exe'; CommandLine='codex app-server'; ParentProcessId=2}
   4 = @{Name='codex.exe'; CommandLine='codex resume abc'; ParentProcessId=0}
   5 = @{Name='codex.exe'; CommandLine='codex app-server daemon'; ParentProcessId=4}
 }
 if (!(Test-Independent $tree[1] $tree)) {exit 1}
 if (!(Test-Independent $tree[3] $tree)) {exit 2}
 if (Test-Independent $tree[4] $tree) {exit 3}
 if (Test-Independent $tree[5] $tree) {exit 4}
 `
	if out, err := exec.Command("pwsh.exe", "-NoProfile", "-NonInteractive", "-Command", code).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
