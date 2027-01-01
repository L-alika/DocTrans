//go:build !windows

package core

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func assertExitFixtureProcessEnded(t *testing.T, pid string) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("native PID assertion requires Linux /proc or Windows handle")
	}
	if _, e := os.Stat(filepath.Join("/proc", pid)); !os.IsNotExist(e) {
		t.Fatal("exact synthetic child still running", pid, e)
	}
}
