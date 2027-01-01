//go:build !windows

package datadir

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDataRootUnwritableAndRecovery(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission fixture must run as non-root")
	}
	root := t.TempDir()
	exe := fixtureExe(t, filepath.Join(root, "app"))
	dir := mk(t, filepath.Join(root, "data"))
	l := acquire(t, exe, dir, dir)
	l.Close()
	put(t, filepath.Join(dir, "license.dat"), "synthetic old bytes")
	if e := os.Chmod(dir, 0500); e != nil {
		t.Fatal(e)
	}
	defer os.Chmod(dir, 0700)
	requireFailure(t, exe, dir, errAccess)
	noProbe(t, dir)
	if b, e := os.ReadFile(filepath.Join(dir, "license.dat")); e != nil || string(b) != "synthetic old bytes" {
		t.Fatal("changed old data", e)
	}
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	l = acquire(t, exe, dir, dir)
	l.Close()
	requireMissing(t, filepath.Join(filepath.Dir(exe), DataName))
	t.Log("real chmod50 directory rejects write probe after lock, no fallback; restoring permission permits restart, old bytes preserved")
}
