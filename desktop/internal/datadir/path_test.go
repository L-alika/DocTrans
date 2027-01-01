package datadir

import (
	"bufio"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const slotA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const slotB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
const testInstallID = "cccccccccccccccccccccccccccccccc"

func mk(t *testing.T, path string) string {
	t.Helper()
	if e := os.MkdirAll(path, 0700); e != nil {
		t.Fatal(e)
	}
	return path
}
func put(t *testing.T, path, text string) {
	t.Helper()
	if e := os.WriteFile(path, []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
}
func fixtureExe(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(mk(t, dir), "DocTrans.exe")
	put(t, p, "executable placeholder; never executed")
	return p
}
func requireMissing(t *testing.T, p string) {
	t.Helper()
	if _, e := os.Lstat(p); !errors.Is(e, os.ErrNotExist) {
		t.Fatalf("expected no path: %s %v", filepath.Base(p), e)
	}
}
func testID(exe string) string {
	if insideReservedSlot(filepath.Dir(exe)) || strings.EqualFold(filepath.Base(filepath.Dir(filepath.Dir(exe))), "slots") {
		return testInstallID
	}
	return ""
}
func requireFailure(t *testing.T, exe, override string, want error) {
	t.Helper()
	l, e := Open(exe, override, testID(exe))
	if l != nil {
		l.Close()
		t.Fatal("unexpected lease")
	}
	if e == nil {
		t.Fatal("missing failure reason")
	}
	if strings.Contains(e.Error(), exe) || filepath.IsAbs(override) && strings.Contains(e.Error(), override) {
		t.Fatal("sensitive path disclosed")
	}
	if !errors.Is(e, want) {
		t.Fatalf("error = %v, want %v", e, want)
	}
}
func acquire(t *testing.T, exe, override, expected string) *Lease {
	t.Helper()
	l, e := Open(exe, override, testID(exe))
	if e != nil {
		t.Fatal(e)
	}
	if !samePath(l.Dir(), expected) {
		l.Close()
		t.Fatal("incorrect data binding")
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}
func noProbe(t *testing.T, dir string) {
	t.Helper()
	v, e := filepath.Glob(filepath.Join(dir, ".doctrans-write-check-*"))
	if e != nil || len(v) != 0 {
		t.Fatal("probe not cleaned", e)
	}
}

func TestDataRootPortableAndExplicit(t *testing.T) {
	root := t.TempDir()
	exe := fixtureExe(t, filepath.Join(root, "便携 测试"))
	dir := filepath.Join(filepath.Dir(exe), DataName)
	requireMissing(t, dir)
	l := acquire(t, exe, "", dir)
	noProbe(t, dir)
	put(t, filepath.Join(dir, "preferences.json"), `{"Mode":"archive","Dark":true}`)
	requireFailure(t, exe, "", errBusy)
	l.Close()
	l = acquire(t, exe, "", dir)
	l.Close()
	// An explicitly selected existing sibling need not have a fixed name.
	custom := mk(t, filepath.Join(root, "独立资料"))
	l = acquire(t, exe, custom, custom)
	l.Close()
	requireMissing(t, filepath.Join(custom, "preferences.json"))
	requireFailure(t, exe, "relative-data", errPath)
	requireFailure(t, exe, filepath.Join(root, "missing"), errMissing)
	requireMissing(t, filepath.Join(root, "missing"))
	requireFailure(t, exe, filepath.Dir(exe), errPath)
	requireFailure(t, exe, root, errPath)
	if b, e := os.ReadFile(filepath.Join(dir, "preferences.json")); e != nil || string(b) != `{"Mode":"archive","Dark":true}` {
		t.Fatal("source changed", e)
	}
	t.Log("portable first launch/restart, Unicode/space and explicitly selected existing local directory; relative/missing/ancestor refused, no fallback")
}
func TestDataRootSlotsRequireStableExistingRoot(t *testing.T) {
	root := mk(t, filepath.Join(t.TempDir(), "自选安装根"))
	a := fixtureExe(t, filepath.Join(root, "slots", slotA))
	b := fixtureExe(t, filepath.Join(root, "slots", slotB))
	stable := filepath.Join(root, DataName)
	requireFailure(t, a, "", errBinding)
	requireFailure(t, a, stable, errMissing)
	requireMissing(t, stable)
	requireMissing(t, filepath.Join(filepath.Dir(a), DataName))
	mk(t, stable)
	// Even a pre-existing empty directory is not an activated installation.
	// Only an explicit matching ID from the launcher plus precreated marker
	// can admit a newly prepared root.
	requireFailure(t, a, stable, errIdentity)
	requireMissing(t, filepath.Join(stable, lockName))
	if l, e := Open(a, stable, ""); l != nil || !errors.Is(e, errIdentity) {
		t.Fatal("missing install identity accepted")
	}
	put(t, filepath.Join(stable, IdentityName), "bad-marker")
	requireFailure(t, a, stable, errIdentity)
	put(t, filepath.Join(stable, IdentityName), testInstallID+"\n")
	if l, e := Open(a, stable, strings.Repeat("d", 32)); l != nil || !errors.Is(e, errIdentity) {
		t.Fatal("different install identity accepted")
	}
	requireMissing(t, filepath.Join(stable, lockName))
	put(t, filepath.Join(stable, "license.dat"), "synthetic only")
	put(t, filepath.Join(stable, "personal.txt"), "keep")
	requireFailure(t, a, filepath.Join(filepath.Dir(a), DataName), errBinding)
	requireFailure(t, a, mk(t, filepath.Join(root, "foreign")), errBinding)
	requireFailure(t, b, "", errBinding)
	l := acquire(t, a, stable, stable)
	requireFailure(t, b, stable, errBusy)
	l.Close()
	l = acquire(t, b, stable, stable)
	l.Close()
	bad := fixtureExe(t, filepath.Join(root, "slots", slotA, "nested"))
	requireFailure(t, bad, "", errLayout)
	invalid := fixtureExe(t, filepath.Join(root, "slots", "not-an-id"))
	requireFailure(t, invalid, "", errLayout)
	portable := fixtureExe(t, filepath.Join(root, "portable"))
	requireFailure(t, portable, stable, errLayout)
	if l, e := Open(portable, stable, testInstallID); l != nil || !errors.Is(e, errLayout) {
		t.Fatal("portable admitted install identity")
	}
	requireFailure(t, portable, mk(t, filepath.Join(root, "slots", slotA, "not-data")), errPath)
	for _, exe := range []string{a, b, bad, invalid} {
		requireMissing(t, filepath.Join(filepath.Dir(exe), DataName))
	}
	// An inactive slot that once held old-version data must block, not silently
	// discard old data or replace it by the stable directory.
	old := mk(t, filepath.Join(filepath.Dir(a), DataName))
	put(t, filepath.Join(old, "tasks.json"), "synthetic legacy bytes")
	requireFailure(t, b, stable, errLegacy)
	for p, want := range map[string]string{filepath.Join(old, "tasks.json"): "synthetic legacy bytes", filepath.Join(stable, "license.dat"): "synthetic only", filepath.Join(stable, "personal.txt"): "keep"} {
		data, e := os.ReadFile(p)
		if e != nil || string(data) != want {
			t.Fatal("source changed", e)
		}
	}
	noProbe(t, stable)
	t.Log("slots A/B share prebound directory; missing/malformed/foreign identity, existing empty root, portable-to-managed and prior slot-local data all blocked, original bytes preserved")
}
func TestDataRootRejectsLinkAndCollision(t *testing.T) {
	root := t.TempDir()
	exe := fixtureExe(t, filepath.Join(root, "app"))
	external := mk(t, filepath.Join(root, "external"))
	put(t, filepath.Join(external, "keep"), "external original")
	finger := sha256.Sum256([]byte("external original"))
	assertExternal := func() {
		t.Helper()
		b, e := os.ReadFile(filepath.Join(external, "keep"))
		if e != nil || sha256.Sum256(b) != finger {
			t.Fatal("external source modified", e)
		}
		v, e := os.ReadDir(external)
		if e != nil || len(v) != 1 {
			t.Fatal("external path changed", v, e)
		}
	}
	t.Run("directory-link", func(t *testing.T) {
		p := filepath.Join(root, "link")
		if e := os.Symlink(external, p); e != nil {
			t.Skip("symlink unavailable on test platform")
		}
		requireFailure(t, exe, p, errUnsafe)
		assertExternal()
	})
	t.Run("ancestor-link", func(t *testing.T) {
		p := filepath.Join(root, "linked-parent")
		if e := os.Symlink(external, p); e != nil {
			t.Skip("symlink unavailable on test platform")
		}
		requireFailure(t, exe, filepath.Join(p, "missing"), errUnsafe)
		assertExternal()
	})
	t.Run("managed-link", func(t *testing.T) {
		d := mk(t, filepath.Join(root, "managed-link"))
		if e := os.Symlink(filepath.Join(external, "keep"), filepath.Join(d, "trial.json.tmp")); e != nil {
			t.Skip("symlink unavailable on test platform")
		}
		requireFailure(t, exe, d, errUnsafe)
		assertExternal()
		requireMissing(t, filepath.Join(d, lockName))
	})
	t.Run("managed-dir-link", func(t *testing.T) {
		d := mk(t, filepath.Join(root, "webview-link"))
		if e := os.Symlink(external, filepath.Join(d, "webview")); e != nil {
			t.Skip("symlink unavailable on test platform")
		}
		requireFailure(t, exe, d, errUnsafe)
		assertExternal()
	})
	t.Run("managed-hardlink", func(t *testing.T) {
		d := mk(t, filepath.Join(root, "hardlink"))
		if e := os.Link(filepath.Join(external, "keep"), filepath.Join(d, "machine-id")); e != nil {
			t.Skip("hardlink unavailable on test platform")
		}
		requireFailure(t, exe, d, errUnsafe)
		assertExternal()
	})
	t.Run("lock-link", func(t *testing.T) {
		d := mk(t, filepath.Join(root, "lock-link"))
		if e := os.Symlink(filepath.Join(external, "keep"), filepath.Join(d, lockName)); e != nil {
			t.Skip("symlink unavailable on test platform")
		}
		requireFailure(t, exe, d, errUnsafe)
		assertExternal()
	})
	t.Run("lock-hardlink", func(t *testing.T) {
		d := mk(t, filepath.Join(root, "lock-hardlink"))
		source := filepath.Join(root, "empty-external")
		put(t, source, "")
		if e := os.Link(source, filepath.Join(d, lockName)); e != nil {
			t.Skip("hardlink unavailable on test platform")
		}
		requireFailure(t, exe, d, errUnsafe)
		if st, e := os.Stat(source); e != nil || st.Size() != 0 {
			t.Fatal("external file modified", e)
		}
	})
	t.Run("file-not-directory", func(t *testing.T) {
		p := filepath.Join(root, "regular")
		put(t, p, "user file")
		requireFailure(t, exe, p, errUnsafe)
		if b, e := os.ReadFile(p); e != nil || string(b) != "user file" {
			t.Fatal("user file modified", e)
		}
	})
	t.Run("lock-collision", func(t *testing.T) {
		d := mk(t, filepath.Join(root, "lock-collision"))
		p := filepath.Join(d, lockName)
		put(t, p, "arbitrary user bytes")
		requireFailure(t, exe, d, errUnsafe)
		if b, e := os.ReadFile(p); e != nil || string(b) != "arbitrary user bytes" {
			t.Fatal("collision modified", e)
		}
	})
	t.Run("record-type", func(t *testing.T) {
		d := mk(t, filepath.Join(root, "record"))
		mk(t, filepath.Join(d, "tasks.json"))
		requireFailure(t, exe, d, errUnsafe)
	})
}
func TestDataRootIdentityWitnessRefusesLinks(t *testing.T) {
	root := t.TempDir()
	exe := fixtureExe(t, filepath.Join(root, "slots", slotA))
	dir := mk(t, filepath.Join(root, DataName))
	outside := filepath.Join(root, "unrelated-marker")
	put(t, outside, testInstallID+"\n")
	idPath := filepath.Join(dir, IdentityName)
	t.Run("symlink", func(t *testing.T) {
		if e := os.Symlink(outside, idPath); e != nil {
			t.Skip("symlink unavailable")
		}
		defer os.Remove(idPath)
		requireFailure(t, exe, dir, errUnsafe)
		requireMissing(t, filepath.Join(dir, lockName))
	})
	t.Run("hardlink", func(t *testing.T) {
		if e := os.Link(outside, idPath); e != nil {
			t.Skip("hardlink unavailable")
		}
		defer os.Remove(idPath)
		requireFailure(t, exe, dir, errUnsafe)
		requireMissing(t, filepath.Join(dir, lockName))
	})
	if b, e := os.ReadFile(outside); e != nil || string(b) != testInstallID+"\n" {
		t.Fatal("outside marker changed", e)
	}
}

// Test-only analogue of the main process's rooted lease: do not close it
// at simulated window shutdown or on helper return. OS process exit frees
// the handle, including when the child is forcibly terminated.
var childLifetimeLease *Lease

func TestDataRootChild(t *testing.T) {
	// Test-only subprocess: only explicit synthetic paths from the parent.
	if os.Getenv("DOCTRANS_SYNTHETIC_LOCK_CHILD") != "yes" {
		t.Skip("subprocess helper")
	}
	// Require the parent's generated synthetic marker and exact layout
	// before touching any path supplied by an environment variable.
	exe, dir := os.Getenv("DOCTRANS_SYNTHETIC_EXE"), os.Getenv("DOCTRANS_SYNTHETIC_DATA")
	root := filepath.Dir(dir)
	marker, e := os.ReadFile(filepath.Join(root, "synthetic-lock-fixture"))
	if e != nil || string(marker) != "DocTrans synthetic lock fixture" || !samePath(dir, filepath.Join(root, DataName)) || !samePath(exe, filepath.Join(root, "slots", slotA, "DocTrans.exe")) {
		t.Fatal("not a synthetic lock fixture")
	}
	l, e := Open(exe, dir, testInstallID)
	if e != nil {
		t.Fatal(e)
	}
	childLifetimeLease = l
	_, e = os.Stdout.WriteString("LEASE_READY\n")
	if e != nil {
		t.Fatal(e)
	}
	// Simulate the UI event loop ending while a background worker is still
	// draining. The actual lease must survive this boundary.
	var signal [1]byte
	if _, e = io.ReadFull(os.Stdin, signal[:]); e != nil || signal[0] != 'T' {
		t.Fatal("missing synthetic shutdown-tail signal")
	}
	_, e = os.Stdout.WriteString("TAIL_READY\n")
	if e != nil {
		t.Fatal(e)
	}
	// Parent closes stdin for normal process exit (without manual Close),
	// or force-kills the still-active trailing helper.
	_, _ = io.Copy(io.Discard, os.Stdin)
}
func TestDataRootProcessesAndCrashRecovery(t *testing.T) {
	root := t.TempDir()
	a := fixtureExe(t, filepath.Join(root, "slots", slotA))
	b := fixtureExe(t, filepath.Join(root, "slots", slotB))
	stable := mk(t, filepath.Join(root, DataName))
	put(t, filepath.Join(stable, IdentityName), testInstallID+"\n")
	other := mk(t, filepath.Join(root, "other"))
	portable := fixtureExe(t, filepath.Join(root, "portable"))
	put(t, filepath.Join(root, "synthetic-lock-fixture"), "DocTrans synthetic lock fixture")
	for _, crash := range []bool{false, true} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestDataRootChild$", "-test.v")
		cmd.Env = append(os.Environ(), "DOCTRANS_SYNTHETIC_LOCK_CHILD=yes", "DOCTRANS_SYNTHETIC_EXE="+a, "DOCTRANS_SYNTHETIC_DATA="+stable)
		in, e := cmd.StdinPipe()
		if e != nil {
			t.Fatal(e)
		}
		out, e := cmd.StdoutPipe()
		if e != nil {
			t.Fatal(e)
		}
		cmd.Stderr = cmd.Stdout
		if e = cmd.Start(); e != nil {
			t.Fatal(e)
		}
		waited := false
		defer func() {
			if !waited {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}()
		events := make(chan string, 4)
		go func() {
			defer close(events)
			sc := bufio.NewScanner(out)
			for sc.Scan() {
				line := sc.Text()
				if line == "LEASE_READY" || line == "TAIL_READY" {
					events <- line
				}
			}
		}()
		waitFor := func(want string) {
			t.Helper()
			select {
			case got, ok := <-events:
				if !ok || got != want {
					t.Fatalf("child did not reach %s", want)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("child timed out reaching %s", want)
			}
		}
		waitFor("LEASE_READY")
		requireFailure(t, b, stable, errBusy)
		if _, e = in.Write([]byte{'T'}); e != nil {
			t.Fatal(e)
		}
		waitFor("TAIL_READY")
		// Existing UI has ended but child is still alive in a simulated
		// worker shutdown tail. A second slot must remain blocked.
		requireFailure(t, b, stable, errBusy)
		l := acquire(t, portable, other, other)
		l.Close()
		if crash {
			if e = cmd.Process.Kill(); e != nil {
				t.Fatal(e)
			}
		} else {
			if e = in.Close(); e != nil {
				t.Fatal(e)
			}
		}
		e = cmd.Wait()
		waited = true
		if !crash && e != nil {
			t.Fatal(e)
		}
		if crash && e == nil {
			t.Fatal("child was not killed")
		}
		l = acquire(t, b, stable, stable)
		l.Close()
		noProbe(t, stable)
	}
	// File is a stable empty lock anchor, not a permanent "running" flag.
	info, e := os.Stat(filepath.Join(stable, lockName))
	if e != nil || info.Size() != 0 {
		t.Fatal("unexpected lock anchor", e)
	}
	t.Log("real distinct test processes: second slot blocked while active AND during simulated UI-close/background-tail, different root unaffected, normal OS exit without manual Close and force-kill release lock; restart succeeds")
}
