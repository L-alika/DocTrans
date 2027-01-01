//go:build windows

package main

import (
	"bytes"
	"doctrans/desktop/internal/core"
	"os"
	"path/filepath"
	"testing"
)

// Calls the same Wails bindings as the release and task panels, with only
// the directory picker replaced by a private directory supplied by the test.
func TestIntegrityDesktopMigrationPreviewImportAndLiveHistory(t *testing.T) {
	data, source := t.TempDir(), t.TempDir()
	c, e := core.NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	app := &App{dir: data, center: c}
	raw := []byte(`[{"id":"first","name":"历史扫描","status":"PAUSED","files":[{"path":"原件/档案.tif","status":"SUCCESS","name":"档案.tif"}]}]`)
	file := filepath.Join(source, "tasks.json")
	if e = os.WriteFile(file, raw, 0600); e != nil {
		t.Fatal(e)
	}
	preview, e := app.MigrateLegacy(source, true)
	if e != nil || preview.Errors != 0 || !preview.DryRun {
		t.Fatal(preview, e)
	}
	if xs, _ := app.BatchTasks(); len(xs) != 0 {
		t.Fatal("preview modified active session", xs)
	}
	r, e := app.MigrateLegacy(preview.SourceRoot, false)
	if e != nil || r.Errors != 0 || r.Copied != 1 {
		t.Fatal(r, e)
	}
	xs, e := app.BatchTasks()
	if e != nil || len(xs) != 1 || xs[0].Name != "历史扫描" || xs[0].Status != "archived" || xs[0].Done != 1 {
		t.Fatal(xs, e)
	}
	for _, a := range []string{"resume", "retry", "delete"} {
		if e = app.ControlBatchTask(xs[0].ID, a); e == nil {
			t.Fatal("was able to change archived task", a)
		}
	}
	if e = app.RetryBatchItem(xs[0].ID, 0); e == nil {
		t.Fatal("was able to rerun archived file")
	}
	actual, e := os.ReadFile(file)
	if e != nil || !bytes.Equal(raw, actual) {
		t.Fatal("changed legacy source")
	}
}
