package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func imagePreset(name string) ConversionPreset {
	return ConversionPreset{Name: name, Tool: "process", Image: &ImageOptions{Format: "jpeg", Quality: 86, Scale: 50, Gray: true, DPI: 150}}
}
func mustShelf(t *testing.T, dir string) PresetShelf {
	t.Helper()
	s, e := ConversionPresets(dir)
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func changeShelf(t *testing.T, dir, action string, s PresetShelf, p ConversionPreset) PresetShelf {
	t.Helper()
	s, e := ChangeConversionPreset(dir, action, s.Revision, p)
	if e != nil {
		t.Fatal(e)
	}
	return s
}

func TestConversionPresetsStoreOnlyOneTool(t *testing.T) {
	dir := t.TempDir()
	s := mustShelf(t, dir)
	if len(s.Items) != 0 || s.State != "ready" {
		t.Fatal(s)
	}
	ps := []ConversionPreset{
		imagePreset("图片寄送"), {Name: "查询", Tool: "ocr", Ocr: &OcrOptions{DPI: 600, Deskew: true}},
		{Name: "归档", Tool: "ofd", Ofd: &OfdOptions{Mode: "single", DPI: 300}},
		{Name: "办公", Tool: "office", Office: &OfficeOptions{Output: "ofd-double", Deskew: true}},
		{Name: "表格", Tool: "table", Table: &TableOptions{Format: "csv", Deskew: true}},
		{Name: "质检", Tool: "qc", Qc: &QcOptions{DpiWarn: 300, DpiFail: 180, MaxPages: 30}},
	}
	for _, p := range ps {
		s = changeShelf(t, dir, "create", s, p)
	}
	s = mustShelf(t, dir)
	if len(s.Items) != len(ps) {
		t.Fatal(s)
	}
	raw, e := os.ReadFile(filepath.Join(dir, presetFilename))
	if e != nil {
		t.Fatal(e)
	}
	var file struct {
		Version int
		Items   []map[string]any
	}
	if e = json.Unmarshal(raw, &file); e != nil || file.Version != 1 {
		t.Fatalf("%v %+v", e, file)
	}
	for i, obj := range file.Items {
		if len(obj) != 3 || obj["name"] != ps[i].Name || obj["tool"] != ps[i].Tool {
			t.Fatal(obj)
		}
	}
	if _, e := os.Stat(filepath.Join(dir, "tasks.json")); !os.IsNotExist(e) {
		t.Fatalf("preset created task: %v", e)
	}
}

func TestConversionPresetsGuards(t *testing.T) {
	dir := t.TempDir()
	s := changeShelf(t, dir, "create", mustShelf(t, dir), imagePreset(" Résumé  "))
	for _, p := range []ConversionPreset{
		imagePreset("résumé"), imagePreset(""), imagePreset(strings.Repeat("例", 49)), imagePreset("C:\\secrets"),
		{Name: "坏参数", Tool: "ocr", Ocr: &OcrOptions{DPI: 5}}, {Name: "未知", Tool: "watch", Image: &ImageOptions{}},
		{Name: "错工具", Tool: "ofd", Ocr: &OcrOptions{DPI: 300}},
		{Name: "附带", Tool: "table", Table: &TableOptions{Format: "csv"}, Ocr: &OcrOptions{DPI: 300}},
		{Name: "质检", Tool: "qc", Qc: &QcOptions{DpiWarn: 100, DpiFail: 200}},
		{Name: "错误比例", Tool: "process", Image: &ImageOptions{Scale: 105, Format: "keep", Quality: 90}},
	} {
		if _, e := ChangeConversionPreset(dir, "create", s.Revision, p); e == nil {
			t.Fatalf("accepted %+v", p)
		}
	}
	if mustShelf(t, dir).Revision != s.Revision {
		t.Fatal("invalid edits changed data")
	}
	other := imagePreset("RÉSUMÉ")
	other.Image.Scale = 60
	updated := changeShelf(t, dir, "replace", s, other)
	if updated.Items[0].Image.Scale != 60 || updated.Items[0].Name != "Résumé" {
		t.Fatal(updated)
	}
	if _, e := ChangeConversionPreset(dir, "remove", s.Revision, other); e == nil {
		t.Fatal("stale delete accepted")
	}
	empty := changeShelf(t, dir, "remove", updated, ConversionPreset{Name: "Résumé"})
	if len(empty.Items) != 0 {
		t.Fatal(empty)
	}
}

func TestConversionPresetsConcurrentChange(t *testing.T) {
	dir := t.TempDir()
	s := mustShelf(t, dir)
	var wg sync.WaitGroup
	ch := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, e := ChangeConversionPreset(dir, "create", s.Revision, imagePreset(fmt.Sprintf("方案%d", i)))
			ch <- e
		}(i)
	}
	wg.Wait()
	close(ch)
	success := 0
	for e := range ch {
		if e == nil {
			success++
		}
	}
	if success != 1 || len(mustShelf(t, dir).Items) != 1 {
		t.Fatal(success)
	}
}

func TestConversionPresetsExplicitRecovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, presetFilename)
	first := changeShelf(t, dir, "create", mustShelf(t, dir), imagePreset("甲"))
	second := changeShelf(t, dir, "create", first, imagePreset("乙"))
	broken := []byte("{broken")
	if e := os.WriteFile(path, broken, 0600); e != nil {
		t.Fatal(e)
	}
	fallback := mustShelf(t, dir)
	if fallback.State != "backup" || len(fallback.Items) != 1 || fallback.Items[0].Name != "甲" {
		t.Fatal(fallback)
	}
	for _, rev := range []string{second.Revision, fallback.Revision} {
		if _, e := ChangeConversionPreset(dir, "create", rev, imagePreset("丙")); e == nil {
			t.Fatal("silently replaced damaged file")
		}
	}
	check, _ := os.ReadFile(path)
	if !bytes.Equal(check, broken) {
		t.Fatal("read mutated data")
	}
	out := changeShelf(t, dir, "recover", fallback, ConversionPreset{})
	if out.State != "ready" || len(out.Items) != 1 {
		t.Fatal(out)
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "conversion-presets-unreadable-*.json"))
	if len(paths) != 1 {
		t.Fatal(paths)
	}
	raw, _ := os.ReadFile(paths[0])
	if !bytes.Equal(raw, broken) {
		t.Fatal("original corruption lost")
	}
	// Foreign fields, including arbitrary input paths, are not actionable.
	for _, data := range []string{`{"version":2,"items":[]}`, `{"version":1,"items":[{"name":"x","tool":"ocr","ocr":{"DPI":300,"InputPath":"/other"}}]}`} {
		if e := os.WriteFile(path, []byte(data), 0600); e != nil {
			t.Fatal(e)
		}
		view, e := ConversionPresets(dir)
		if strings.Contains(data, "version\":2") {
			if e == nil {
				t.Fatal("future catalog accepted")
			}
			if _, e = ChangeConversionPreset(dir, "recover", out.Revision, ConversionPreset{}); e == nil {
				t.Fatal("future catalog overwritten")
			}
		} else if e != nil || view.State != "backup" {
			t.Fatal(view, e)
		}
	}
	if e := os.WriteFile(path+".bak", []byte{0}, 0600); e != nil {
		t.Fatal(e)
	}
	view := mustShelf(t, dir)
	if view.State != "damaged" || len(view.Items) != 0 {
		t.Fatal(view)
	}
	view = changeShelf(t, dir, "recover", view, ConversionPreset{})
	if view.State != "ready" || len(view.Items) != 0 {
		t.Fatal(view)
	}
}

func TestConversionPresetRealQueueNewFiles(t *testing.T) {
	dir := t.TempDir()
	data := t.TempDir()
	out := t.TempDir()
	s := changeShelf(t, data, "create", mustShelf(t, data), imagePreset("发送归档副本"))
	for i, name := range []string{"上午.png", "下午.png"} {
		p := filepath.Join(dir, name)
		var enc bytes.Buffer
		if e := png.Encode(&enc, image.NewRGBA(image.Rect(0, 0, 120+20*i, 80))); e != nil {
			t.Fatal(e)
		}
		original := sha256.Sum256(enc.Bytes())
		if e := os.WriteFile(p, enc.Bytes(), 0600); e != nil {
			t.Fatal(e)
		}
		// A fresh task center and disk reload represent a new app session.
		c, e := NewTaskCenter(data)
		if e != nil {
			t.Fatal(e)
		}
		loaded := mustShelf(t, data)
		if loaded.Revision != s.Revision {
			t.Fatal("preset changed on apply")
		}
		task, e := c.Create("新批", BatchSpec{Op: "process", Image: *loaded.Items[0].Image}, []File{{Path: p, Kind: "图片", Size: int64(enc.Len())}}, out, false, "manual")
		if e != nil {
			t.Fatal(e)
		}
		if e = c.Start(task.ID); e != nil {
			t.Fatal(e)
		}
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			task, _ = c.Get(task.ID)
			if task.Status == "done" || task.Status == "failed" {
				break
			}
			time.Sleep(time.Millisecond * 10)
		}
		c.SuspendAll()
		if task.Status != "done" || len(task.Items) != 1 || task.Items[0].Path != p {
			t.Fatal(task)
		}
		raw, e := os.ReadFile(task.Items[0].OutputPath)
		if e != nil {
			t.Fatal(e)
		}
		conf, format, e := image.DecodeConfig(bytes.NewReader(raw))
		if e != nil || format != "jpeg" || conf.Width != 60+10*i || conf.Height != 40 {
			t.Fatalf("unexpected output: %v %s %+v", e, format, conf)
		}
		intent, _ := os.ReadFile(p)
		if sha256.Sum256(intent) != original {
			t.Fatal("input changed")
		}
	}
}
