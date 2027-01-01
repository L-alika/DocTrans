package installplan

// This test adapter operates only in synthetic temporary directories. Its
// active.json file models the authoritative generation; it is NOT an
// implementation of Windows registry, launcher, ACL or power-loss behavior.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
)

type memorySource map[string][]byte

func (s memorySource) Open(path string) (io.ReadCloser, error) {
	b, ok := s[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

type fixture struct {
	root, fault string
	mu          sync.Mutex
	attempted   bool
	cancel      context.CancelFunc
	writes      int
}
type fixtureStage struct {
	parent  *fixture
	dir     string
	receipt Receipt
}
type syncedWriter struct{ *os.File }

func (w syncedWriter) Close() error { return errors.Join(w.Sync(), w.File.Close()) }

type failedWriter struct {
	*os.File
	crash bool
}

func (w failedWriter) Write(b []byte) (int, error) {
	n, e := w.File.Write(b[:len(b)/2])
	if e != nil {
		return n, e
	}
	if e = w.Sync(); e != nil {
		return n, e
	}
	if w.crash {
		os.Exit(71)
	}
	return n, syscall.ENOSPC
}
func (f *fixture) OpenExclusive(context.Context) (Session, error) { f.mu.Lock(); return f, nil }
func (f *fixture) Close()                                         { f.mu.Unlock() }
func (f *fixture) Inspect(ctx context.Context) (Snapshot, error) {
	if e := ctx.Err(); e != nil {
		return Snapshot{}, e
	}
	if f.fault == "inspect" || (f.fault == "lost-readback" && f.attempted) {
		return Snapshot{}, errors.New("injected authority read failure")
	}
	s := Snapshot{RootID: rootID, Layout: Fresh, Compatible: true}
	b, e := os.ReadFile(filepath.Join(f.root, "active.json"))
	if e == nil {
		var old Receipt
		if e = json.Unmarshal(b, &old); e != nil {
			return Snapshot{}, e
		}
		s.Active = &old
		s.Layout = Managed
	} else if !errors.Is(e, os.ErrNotExist) {
		return Snapshot{}, e
	}
	items, e := os.ReadDir(filepath.Join(f.root, "slots"))
	if e != nil {
		return Snapshot{}, e
	}
	for _, item := range items {
		s.Occupied = append(s.Occupied, item.Name())
	}
	return s, nil
}
func (f *fixture) CreateSlotExclusive(_ context.Context, r Receipt) (Stage, error) {
	if f.fault == "mkdir" {
		return nil, syscall.ENOSPC
	}
	if !idPattern.MatchString(r.Slot) {
		return nil, errors.New("invalid fixture slot")
	}
	dir := filepath.Join(f.root, "slots", r.Slot)
	if e := os.Mkdir(dir, 0700); e != nil {
		return nil, e
	}
	return &fixtureStage{parent: f, dir: dir, receipt: r}, nil
}
func (s *fixtureStage) Close() {}
func (s *fixtureStage) MakeDir(p string) error {
	if !validPath(p) {
		return errors.New("invalid fixture path")
	}
	return os.Mkdir(filepath.Join(s.dir, filepath.FromSlash(p)), 0700)
}
func (s *fixtureStage) CreateFileExclusive(p string) (io.WriteCloser, error) {
	if !validPath(p) {
		return nil, errors.New("invalid fixture path")
	}
	f, e := os.OpenFile(filepath.Join(s.dir, filepath.FromSlash(p)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return nil, e
	}
	s.parent.writes++
	if s.parent.writes == 2 && (s.parent.fault == "enospc" || s.parent.fault == "crash-mid") {
		return failedWriter{f, s.parent.fault == "crash-mid"}, nil
	}
	return syncedWriter{f}, nil
}
func (s *fixtureStage) inventory() (Manifest, error) {
	m := Manifest{Schema: 1, Version: s.receipt.Version}
	e := filepath.WalkDir(s.dir, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if p == s.dir {
			return nil
		}
		rel, e := filepath.Rel(s.dir, p)
		if e != nil {
			return e
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			m.Dirs = append(m.Dirs, rel)
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return errors.New("nonregular synthetic stage file")
		}
		b, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		m.Files = append(m.Files, File{rel, int64(len(b)), hashBytes(b)})
		return nil
	})
	return m, e
}
func (s *fixtureStage) Seal(context.Context) (Manifest, error) {
	switch s.parent.fault {
	case "extra":
		if e := os.WriteFile(filepath.Join(s.dir, "unknown.txt"), []byte("stray"), 0600); e != nil {
			return Manifest{}, e
		}
	case "tamper":
		if e := os.WriteFile(filepath.Join(s.dir, "DocTrans.exe"), []byte("changed"), 0600); e != nil {
			return Manifest{}, e
		}
	case "extra-directory":
		if e := os.Mkdir(filepath.Join(s.dir, "unexpected"), 0700); e != nil {
			return Manifest{}, e
		}
	case "seal":
		return Manifest{}, io.ErrUnexpectedEOF
	case "crash-before-activation":
		os.Exit(72)
	}
	return s.inventory()
}
func (f *fixture) CompareAndActivate(ctx context.Context, expected Snapshot, r Receipt, stage Stage) error {
	pre, e := f.Inspect(ctx)
	if e != nil || !expected.sameAuthority(pre) {
		return errors.New("fixture CAS mismatch")
	}
	f.attempted = true
	if f.fault == "false-success" {
		return nil
	}
	if f.fault == "registry-error" {
		return errors.New("injected failure before registration publication")
	}
	if f.fault == "tamper-after-seal" {
		s := stage.(*fixtureStage)
		if e = os.WriteFile(filepath.Join(s.dir, "DocTrans.exe"), []byte("changed after verification"), 0600); e != nil {
			return e
		}
	}
	pin, e := fixtureFingerprint(stage.(*fixtureStage))
	if e != nil || pin != r.ManifestSHA {
		return errors.New("stage changed at fixture commit guard")
	}
	// The synthetic single pointer may use rename; this is not proof that
	// multiple independent Windows Registry/shortcut writes are atomic.
	b, _ := json.Marshal(r)
	file, e := os.CreateTemp(f.root, ".fixture-receipt-")
	if e != nil {
		return e
	}
	name := file.Name()
	defer os.Remove(name)
	if _, e = file.Write(b); e != nil {
		file.Close()
		return e
	}
	if e = file.Sync(); e != nil {
		file.Close()
		return e
	}
	if e = file.Close(); e != nil {
		return e
	}
	if e = os.Rename(name, filepath.Join(f.root, "active.json")); e != nil {
		return e
	}
	if f.fault == "cancel-after-activation" {
		f.cancel()
		return context.Canceled
	}
	if f.fault == "crash-after-activation" {
		os.Exit(73)
	}
	if f.fault == "lost-ack" || f.fault == "lost-readback" {
		return errors.New("injected lost activation response")
	}
	return nil
}
func fixtureFingerprint(stage *fixtureStage) (string, error) {
	m, e := stage.inventory()
	if e != nil {
		return "", e
	}
	return Fingerprint(m)
}

func writeFixture(t *testing.T, p string, b []byte) {
	t.Helper()
	if e := os.WriteFile(p, b, 0600); e != nil {
		t.Fatal(e)
	}
}
func setup(t *testing.T) (*fixture, Receipt) {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"slots", "slots/" + previous, "DocTrans-Go-Data", "personal"} {
		if e := os.Mkdir(filepath.Join(root, d), 0700); e != nil {
			t.Fatal(e)
		}
	}
	oldManifest := Manifest{Schema: 1, Version: "1.9.0"}
	for name, b := range map[string][]byte{"DocTrans.exe": []byte("previous executable surrogate"), "README.md": []byte("old notice"), "LICENSE.txt": []byte("old license")} {
		writeFixture(t, filepath.Join(root, "slots", previous, name), b)
		oldManifest.Files = append(oldManifest.Files, File{name, int64(len(b)), hashBytes(b)})
	}
	old := Receipt{InstallID: owner, Slot: previous, Revision: 7, Version: "1.9.0", ManifestSHA: pin(t, oldManifest)}
	jsonOld, _ := json.Marshal(old)
	writeFixture(t, filepath.Join(root, "active.json"), jsonOld)
	writeFixture(t, filepath.Join(root, "DocTrans-Go-Data", "license.dat"), []byte("synthetic activation only"))
	writeFixture(t, filepath.Join(root, "DocTrans-Go-Data", "tasks.json"), []byte("synthetic existing task history"))
	writeFixture(t, filepath.Join(root, "personal", "original.pdf"), []byte("synthetic personal source"))
	writeFixture(t, filepath.Join(root, "README.md"), []byte("user file with product-name collision"))
	writeFixture(t, filepath.Join(root, ".install-plan-fixture"), []byte("synthetic fixtures only"))
	return &fixture{root: root}, old
}
func preserved(t *testing.T, f *fixture) map[string]string {
	t.Helper()
	proof := map[string]string{}
	for _, r := range []string{"slots/" + previous, "DocTrans-Go-Data", "personal", "README.md"} {
		e := filepath.WalkDir(filepath.Join(f.root, r), func(p string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			rel, _ := filepath.Rel(f.root, p)
			info, e := d.Info()
			if e != nil {
				return e
			}
			if d.IsDir() {
				proof[rel] = "directory:" + info.Mode().String()
				return nil
			}
			b, e := os.ReadFile(p)
			if e != nil {
				return e
			}
			proof[rel] = info.Mode().String() + ":" + hashBytes(b)
			return nil
		})
		if e != nil {
			t.Fatal(e)
		}
	}
	return proof
}
func receiptBytes(t *testing.T, f *fixture) []byte {
	t.Helper()
	b, e := os.ReadFile(filepath.Join(f.root, "active.json"))
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func proposed(t *testing.T, f *fixture) (*Plan, memorySource) {
	t.Helper()
	data := example()
	m := sampleManifest("2.0.0", data)
	s, e := f.Inspect(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	p, e := Prepare(s, m, pin(t, m), owner, target)
	if e != nil {
		t.Fatal(e)
	}
	return p, memorySource(data)
}
func TestFilesystemFaultsPreservePriorGenerationAndData(t *testing.T) {
	for _, fault := range []string{"inspect", "mkdir", "enospc", "source-short", "source-same-size-corrupt", "false-success", "extra", "extra-directory", "tamper", "seal", "tamper-after-seal", "registry-error", "slot-conflict", "stale-plan", "cancelled"} {
		t.Run(fault, func(t *testing.T) {
			f, _ := setup(t)
			p, src := proposed(t, f)
			// The stale plan guard runs before any exclusive creation.
			if fault == "stale-plan" {
				changed := *p.expect.Active
				changed.Revision++
				b, _ := json.Marshal(changed)
				writeFixture(t, filepath.Join(f.root, "active.json"), b)
			}
			if fault == "slot-conflict" {
				dir := filepath.Join(f.root, "slots", target)
				if e := os.Mkdir(dir, 0700); e != nil {
					t.Fatal(e)
				}
				writeFixture(t, filepath.Join(dir, "sentinel"), []byte("someone else's slot"))
			}
			before := preserved(t, f)
			active := receiptBytes(t, f)
			f.fault = fault
			if fault == "source-short" {
				src["DocTrans.exe"] = []byte("partial")
			}
			if fault == "source-same-size-corrupt" {
				src["DocTrans.exe"] = bytes.Repeat([]byte("!"), len(src["DocTrans.exe"]))
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if fault == "cancelled" {
				cancel()
			}
			r, e := Execute(ctx, f, p, src)
			if e == nil || r.State != NotCommitted {
				t.Fatal("unexpected result", r, e)
			}
			if !reflect.DeepEqual(before, preserved(t, f)) || !bytes.Equal(active, receiptBytes(t, f)) {
				t.Fatal("old version, user data or receipt changed")
			}
			if fault == "slot-conflict" {
				b, e := os.ReadFile(filepath.Join(f.root, "slots", target, "sentinel"))
				if e != nil || string(b) != "someone else's slot" {
					t.Fatal("foreign slot changed", e)
				}
			}
			if fault == "inspect" || fault == "mkdir" || fault == "stale-plan" || fault == "cancelled" {
				if _, e := os.Stat(filepath.Join(f.root, "slots", target)); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("unexpected stage creation", e)
				}
			}
			t.Logf("%s: %s (%v); previous bytes identical", fault, r.State, e)
		})
	}
}

func TestFilesystemSuccessAndUncertainReceiptReconciliation(t *testing.T) {
	for _, fault := range []string{"", "lost-ack", "lost-readback", "cancel-after-activation"} {
		t.Run("activation-"+fault, func(t *testing.T) {
			f, _ := setup(t)
			before := preserved(t, f)
			p, src := proposed(t, f)
			f.fault = fault
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f.cancel = cancel
			r, e := Execute(ctx, f, p, src)
			if fault == "lost-readback" {
				if r.State != Indeterminate || e == nil {
					t.Fatal("uncertainty ignored", r, e)
				}
			} else if r.State != Committed || e != nil {
				t.Fatal("valid commit unrecognized", r, e)
			}
			if !reflect.DeepEqual(before, preserved(t, f)) {
				t.Fatal("previous generation or data changed")
			}
			f.fault = ""
			s, e := f.Inspect(context.Background())
			if e != nil || s.Active == nil || *s.Active != p.Next() {
				t.Fatal("receipt incorrect", s, e)
			}
			stage := &fixtureStage{parent: f, dir: filepath.Join(f.root, "slots", target), receipt: p.Next()}
			h, e := fixtureFingerprint(stage)
			if e != nil || h != s.Active.ManifestSHA {
				t.Fatal("incomplete active slot", h, e)
			}
			if again, e := Execute(context.Background(), f, p, src); e == nil || again.State != NotCommitted {
				t.Fatal("stale transaction could repeat", again, e)
			}
		})
	}
}

func TestFreshRootWithRetainedData(t *testing.T) {
	for _, fault := range []string{"registry-error", "lost-ack", ""} {
		t.Run("fresh-"+fault, func(t *testing.T) {
			root := t.TempDir()
			for _, name := range []string{"slots", "DocTrans-Go-Data"} {
				if e := os.Mkdir(filepath.Join(root, name), 0700); e != nil {
					t.Fatal(e)
				}
			}
			retained := filepath.Join(root, "DocTrans-Go-Data", "license.dat")
			sentinel := []byte("synthetic existing authorization")
			writeFixture(t, retained, sentinel)
			f := &fixture{root: root}
			p, src := proposed(t, f)
			if p.Next().Revision != 1 {
				t.Fatal("invalid initial generation")
			}
			f.fault = fault
			r, e := Execute(context.Background(), f, p, src)
			data, readErr := os.ReadFile(retained)
			if readErr != nil || !bytes.Equal(sentinel, data) {
				t.Fatal("reinstall changed retained login/authorization data")
			}
			if fault == "registry-error" {
				if e == nil || r.State != NotCommitted {
					t.Fatal("first registration failure reported success", r, e)
				}
				if _, e = os.Stat(filepath.Join(root, "active.json")); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("failed first activation became visible", e)
				}
			} else if e != nil || r.State != Committed {
				t.Fatal("first activation failed", r, e)
			}
		})
	}
}

func TestMissingActiveSlotStopsBeforeWriting(t *testing.T) {
	f, _ := setup(t)
	p, src := proposed(t, f)
	if e := os.Rename(filepath.Join(f.root, "slots", previous), filepath.Join(f.root, "slots", "test-displaced")); e != nil {
		t.Fatal(e)
	}
	oldReceipt := receiptBytes(t, f)
	r, e := Execute(context.Background(), f, p, src)
	if e == nil || r.State != NotCommitted || !bytes.Equal(oldReceipt, receiptBytes(t, f)) {
		t.Fatal("broken previous generation accepted", r, e)
	}
	if _, e := os.Stat(filepath.Join(f.root, "slots", target)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("new slot created before ownership recovery", e)
	}
}

func TestConcurrentPlansOnlyOneActivation(t *testing.T) {
	f, _ := setup(t)
	before := preserved(t, f)
	p, src := proposed(t, f)
	s, e := f.Inspect(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	m := p.Manifest()
	p2, e := Prepare(s, m, pin(t, m), owner, "cccccccccccccccccccccccccccccccc")
	if e != nil {
		t.Fatal(e)
	}
	outcomes := make(chan Outcome, 2)
	for _, p := range []*Plan{p, p2} {
		go func(p *Plan) { r, _ := Execute(context.Background(), f, p, src); outcomes <- r }(p)
	}
	a, b := <-outcomes, <-outcomes
	if a.State == b.State || (a.State != Committed && b.State != Committed) {
		t.Fatal("exactly one plan must win", a, b)
	}
	if !reflect.DeepEqual(before, preserved(t, f)) {
		t.Fatal("concurrent plans modified user data")
	}
	items, e := os.ReadDir(filepath.Join(f.root, "slots"))
	if e != nil || len(items) != 2 {
		t.Fatal("stale plan created a version slot", items, e)
	}
}

func TestInstallPlanCrashChild(t *testing.T) {
	root := os.Getenv("DOCTRANS_SYNTHETIC_CRASH_ROOT")
	fault := os.Getenv("DOCTRANS_SYNTHETIC_CRASH_FAULT")
	if root == "" || fault == "" {
		t.Skip("run via crash harness")
	}
	b, e := os.ReadFile(filepath.Join(root, ".install-plan-fixture"))
	if e != nil || string(b) != "synthetic fixtures only" || !strings.HasPrefix(fault, "crash-") {
		t.Fatal("not a synthetic harness root")
	}
	f := &fixture{root: root}
	p, src := proposed(t, f)
	f.fault = fault
	r, e := Execute(context.Background(), f, p, src)
	t.Fatal("child did not terminate at injected checkpoint", r, e)
}
func TestFilesystemCrashRecovery(t *testing.T) {
	for i, fault := range []string{"crash-mid", "crash-before-activation", "crash-after-activation"} {
		t.Run(fault, func(t *testing.T) {
			f, old := setup(t)
			before := preserved(t, f)
			previousBytes := receiptBytes(t, f)
			cmd := exec.Command(os.Args[0], "-test.run=^TestInstallPlanCrashChild$")
			cmd.Env = append(os.Environ(), "DOCTRANS_SYNTHETIC_CRASH_ROOT="+f.root, "DOCTRANS_SYNTHETIC_CRASH_FAULT="+fault)
			out, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 71+i {
				t.Fatal("child crash not observed", e, string(out))
			}
			if !reflect.DeepEqual(before, preserved(t, f)) {
				t.Fatal("terminated worker modified old version or data")
			}
			s, e := f.Inspect(context.Background())
			if e != nil {
				t.Fatal(e)
			}
			if i < 2 {
				if s.Active == nil || *s.Active != old || !bytes.Equal(previousBytes, receiptBytes(t, f)) {
					t.Fatal("precommit crash changed receipt", s)
				}
				data := example()
				m := sampleManifest("2.0.0", data)
				d := pin(t, m)
				if _, e := Prepare(s, m, d, owner, target); e == nil {
					t.Fatal("abandoned slot reused")
				}
				const nextSlot = "cccccccccccccccccccccccccccccccc"
				p, e := Prepare(s, m, d, owner, nextSlot)
				if e != nil {
					t.Fatal(e)
				}
				r, e := Execute(context.Background(), f, p, memorySource(data))
				if e != nil || r.State != Committed || !reflect.DeepEqual(before, preserved(t, f)) {
					t.Fatal("new explicit slot could not safely recover", r, e)
				}
				if _, e := os.Stat(filepath.Join(f.root, "slots", target)); e != nil {
					t.Fatal("abandoned slot silently erased", e)
				}
			} else {
				if s.Active == nil || s.Active.Revision != old.Revision+1 || s.Active.Slot != target {
					t.Fatal("postcommit crash lost committed generation", s)
				}
				h, e := fixtureFingerprint(&fixtureStage{parent: f, dir: filepath.Join(f.root, "slots", target), receipt: *s.Active})
				if e != nil || h != s.Active.ManifestSHA {
					t.Fatal("postcommit crash active bytes incomplete", h, e)
				}
			}
			t.Logf("process exit %d, active generation %d, source fingerprints unchanged", exit.ExitCode(), s.Active.Revision)
		})
	}
}
