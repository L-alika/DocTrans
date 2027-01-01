package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"doctrans/desktop/internal/datadir"
)

func TestStableDataRootPreservesRealServices(t *testing.T) {
	root := t.TempDir()
	mk := func(path string) string {
		t.Helper()
		if e := os.MkdirAll(path, 0700); e != nil {
			t.Fatal(e)
		}
		return path
	}
	put := func(path string, b []byte) {
		t.Helper()
		if e := os.WriteFile(path, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	exe := func(id string) string {
		p := filepath.Join(mk(filepath.Join(root, "slots", id)), "DocTrans.exe")
		put(p, []byte("synthetic executable placeholder, not executed"))
		return p
	}
	a, b := exe(strings.Repeat("a", 32)), exe(strings.Repeat("b", 32))
	data := filepath.Join(root, datadir.DataName)
	installID := strings.Repeat("c", 32)
	// A future installer/launcher must provide the stable directory explicitly.
	// We model only that path contract: no installer, registry or shortcut writes.
	if l, e := datadir.Open(a, data, installID); e == nil || l != nil {
		t.Fatal("missing installed data path accepted")
	}
	mk(data)
	put(filepath.Join(data, datadir.IdentityName), []byte(installID+"\n"))
	l, e := datadir.Open(a, data, installID)
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	dir := l.Dir()
	if e = Save(dir, Settings{Mode: "archive", Dark: true}); e != nil {
		t.Fatal(e)
	}
	p0, e := ConversionPresets(dir)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = ChangeConversionPreset(dir, "create", p0.Revision, ConversionPreset{Name: "合成方案", Tool: "ocr", Ocr: &OcrOptions{DPI: 150}}); e != nil {
		t.Fatal(e)
	}
	src := writeDoubleLayerPDF(t, mk(filepath.Join(root, "source")), "synthetic.pdf", sampleOcrPage("合成目录回归 甲"), sampleOcrPage("合成目录回归 乙"))
	output := mk(filepath.Join(root, "products"))
	product := filepath.Join(output, "personal-result.pdf")
	original, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	put(product, original)
	// Create ordinary persisted structures using current core serialization.
	// Do not start any conversion or watch task, and never inspect real NICs.
	center, e := NewTaskCenter(dir)
	if e != nil {
		t.Fatal(e)
	}
	center.seq = 1
	center.tasks = []*BatchTask{{ID: "synthetic-1", Name: "合成待办", Status: "paused", OutputDir: output, Spec: BatchSpec{Op: "ocr", Ocr: OcrOptions{DPI: 150}}, Items: []BatchItem{{Path: src, Name: "synthetic.pdf", Kind: "PDF", Status: "pending"}}}}
	if e = center.persistLocked(); e != nil {
		t.Fatal(e)
	}
	w, e := NewWatchService(dir, center)
	if e != nil {
		t.Fatal(e)
	}
	w.rules = []*WatchRule{{ID: "synthetic-rule", Name: "合成停用规则", Enabled: false, SourceDir: filepath.Dir(src), OutputDir: output, Spec: BatchSpec{Op: "ocr", Ocr: OcrOptions{DPI: 150}}, Disposition: "keep", ScanIntervalSec: 15, StableScans: 2, MaxAttempts: 3}}
	if e = w.persistLocked(); e != nil {
		t.Fatal(e)
	}
	ix, e := NewFulltextIndex(dir)
	if e != nil {
		t.Fatal(e)
	}
	if p := ix.IndexFiles([]string{src}, nil); p.Indexed != 1 || p.Failed > 0 {
		t.Fatal(p)
	}
	tpl, e := SaveArchiveTemplate(dir, MetaTemplate{ID: "synthetic-template", Name: "合成模板", Fields: []MetaField{{Key: "title", Label: "题名", Type: "TEXT", Required: true}}})
	if e != nil {
		t.Fatal(e)
	}
	rec := []MetaRecord{{DocID: src, FileName: "synthetic.pdf", TemplateID: tpl.ID, Values: map[string]string{"title": "合成著录"}}}
	raw, e := json.Marshal(rec)
	if e != nil {
		t.Fatal(e)
	}
	put(filepath.Join(dir, "doc-metadata.json"), raw)
	put(filepath.Join(dir, "personal-note.txt"), []byte("synthetic unrelated user file"))
	if e = SaveUpdateConfig(dir, UpdateConfig{}); e != nil {
		t.Fatal(e)
	}
	// Generate a test key in memory and use a fixed time/no-NIC environment.
	// This exercises the actual license fallback identity and trial store
	// without reading the machine's real network interfaces or licensing.
	key, pub := testKeyPair(t)
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	env := licenseEnv{dataDir: dir, publicKey: pub, now: now}
	old := env.status()
	code, e := IssueLicenseCode(old.MachineCode, 90, []string{"convert"}, key, now)
	if e != nil {
		t.Fatal(e)
	}
	old, e = env.activate(code)
	if e != nil || old.State != "licensed" {
		t.Fatal("synthetic activation failed")
	}
	l.Close()
	// Every original file (including both slot placeholders, source/result,
	// unrelated user bytes, lock anchor and all persistent state) must retain
	// exact SHA-256 and mode. Record no license, paths, keys or private data.
	fingerprint := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		e := filepath.Walk(root, func(path string, info os.FileInfo, e error) error {
			if e != nil {
				return e
			}
			if info.IsDir() {
				return nil
			}
			rel, e := filepath.Rel(root, path)
			if e != nil {
				return e
			}
			content, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			sum := sha256.Sum256(content)
			out[rel] = hex.EncodeToString(sum[:]) + ":" + info.Mode().String()
			return nil
		})
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	snapshot := fingerprint()
	for i, exe := range []string{b, b, a, b} {
		lease, e := datadir.Open(exe, data, installID)
		if e != nil {
			t.Fatal(e)
		}
		d := lease.Dir()
		p, e := Load(d)
		if e != nil || p != (Settings{Mode: "archive", Dark: true}) {
			t.Fatal("preferences lost", e)
		}
		s, e := ConversionPresets(d)
		if e != nil || len(s.Items) != 1 || s.Items[0].Name != "合成方案" {
			t.Fatal("preset lost", e)
		}
		c, e := NewTaskCenter(d)
		if e != nil {
			t.Fatal(e)
		}
		task, ok := c.Get("synthetic-1")
		if !ok || task.Status != "paused" || task.OutputDir != output || len(task.Items) != 1 {
			t.Fatal("task lost")
		}
		w, e := NewWatchService(d, c)
		if e != nil || len(w.Rules()) != 1 || w.Rules()[0].Rule.ID != "synthetic-rule" || w.Rules()[0].Rule.Enabled {
			t.Fatal("watch lost", e)
		}
		x, e := NewFulltextIndex(d)
		if e != nil {
			t.Fatal(e)
		}
		hit := x.Search("目录回归 乙", 10)
		if x.Stats().Docs != 1 || x.Stats().Pages != 2 || hit.Total != 1 || hit.Hits[0].Page != 2 {
			t.Fatal("index lost or source unreadable")
		}
		meta, e := ArchiveRecords(d, "synthetic-template")
		if e != nil || len(meta) != 1 || meta[0].Values["title"] != "合成著录" {
			t.Fatal("archive lost", e)
		}
		env.dataDir = d
		st := env.status()
		if st.State != "licensed" || st.MachineCode != old.MachineCode || st.TrialDaysLeft != old.TrialDaysLeft || !st.HasFeature("convert") || st.HasFeature("ocr") {
			t.Fatal("license or trial identity changed")
		}
		if e = lease.Close(); e != nil {
			t.Fatal(e)
		}
		now := fingerprint()
		if len(now) != len(snapshot) {
			t.Fatal("unexpected created/deleted files")
		}
		for name, sha := range snapshot {
			if now[name] != sha {
				t.Fatalf("original changed (%s)", filepath.Base(name))
			}
		}
		t.Logf("restart %d: same preferences/preset/paused task/disabled watch/2-page index/archival record/test authorization and no-NIC identity; %d files exact SHA-256+mode", i+1, len(snapshot))
	}
	for _, exe := range []string{a, b} {
		if _, e := os.Lstat(filepath.Join(filepath.Dir(exe), datadir.DataName)); !os.IsNotExist(e) {
			t.Fatal("created slot-local data")
		}
	}
}
