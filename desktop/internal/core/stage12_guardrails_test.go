package core

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func featurePDF(catalogAddon string, objects ...string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	pages := []string{"<< /Type /Catalog /Pages 2 0 R " + catalogAddon + " >>", "<< /Type /Pages /Count 1 /Kids [3 0 R] >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 60 60] /Resources <<>> >>"}
	offsets := []int{0}
	for i, v := range append(pages, objects...) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, v)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, o := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), x)
	return b.Bytes()
}
func TestIntegrityPDFInteractiveContentIsNotFlattened(t *testing.T) {
	fixture := map[string][]byte{
		"AcroForm":   featurePDF("/AcroForm 4 0 R", "<< /Fields [5 0 R] >>", "<< /FT /Tx /T (case-name) /V (Original user value) >>"),
		"Attachment": featurePDF("/Names << /EmbeddedFiles << /Names [(case.txt) 4 0 R] >> >>", "<< /Type /Filespec /F (case.txt) /EF << /F 5 0 R >> >>", "<< /Type /EmbeddedFile /Length 3 >>\nstream\nABC\nendstream"),
	}
	for n, b := range fixture {
		t.Run(n, func(t *testing.T) {
			src := fixtureFile(t, t.TempDir(), n+".pdf", b)
			out := t.TempDir()
			r, e := RunOfd([]File{src}, OfdOptions{Mode: "single", DPI: 150}, out, nil, func(string) {}, nil)
			if e == nil || r.Done != 0 || !strings.Contains(e.Error(), "表单或附件") {
				t.Fatal("unsafe success / wrong reason", r, e)
			}
			st, e := os.ReadDir(out)
			if e != nil || len(st) != 0 {
				t.Fatal("left apparent product", st, e)
			}
			actual, e := os.ReadFile(src.Path)
			if e != nil || !bytes.Equal(actual, b) {
				t.Fatal("changed source")
			}
		})
	}
}

func TestIntegrityCancelDoesNotPublishOrCleanUnownedTemp(t *testing.T) {
	c, e := NewTaskCenter(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	src := writeOcrPNG(t, t.TempDir(), "业务原件.png", 12, 12)
	out := t.TempDir()
	start, permit := make(chan struct{}), make(chan struct{})
	c.convertOne = func(spec BatchSpec, file File, w string, eng OcrEngine, step func(string), stop func() bool) (convertOutcome, error) {
		close(start)
		<-permit
		return convertOutcome{data: []byte("worker returned after cancellation"), pages: 1}, nil
	}
	task, e := c.Create("取消", processSpec(), []File{src}, out, true, "manual")
	if e != nil {
		t.Fatal(e)
	}
	oldTemp := filepath.Join(out, ".work-"+task.ID)
	if e = os.Mkdir(oldTemp, 0700); e != nil {
		t.Fatal(e)
	}
	sentinel := filepath.Join(oldTemp, "业务备注.txt")
	if e = os.WriteFile(sentinel, []byte("unrelated file"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = c.Start(task.ID); e != nil {
		t.Fatal(e)
	}
	select {
	case <-start:
	case <-time.After(10 * time.Second):
		close(permit)
		t.Fatal("timeout")
	}
	e = c.Control(task.ID, "cancel")
	close(permit)
	if e != nil {
		t.Fatal(e)
	}
	result := waitTask(t, c, task.ID, "cancelled")
	for c.AnyRunning() {
		time.Sleep(2 * time.Millisecond)
	}
	if result.Done != 0 || result.Items[0].OutputPath != "" {
		t.Fatal(result)
	}
	content, e := os.ReadFile(sentinel)
	if e != nil || string(content) != "unrelated file" {
		t.Fatal("removed someone else's directory", e)
	}
	if _, e = os.Stat(filepath.Join(out, task.Items[0].OutputName)); !os.IsNotExist(e) {
		t.Fatal("late product published", e)
	}
}

func TestIntegrityTerminalEventAllowsImmediateRetry(t *testing.T) {
	c, e := NewTaskCenter(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	files := dummyFiles(t, t.TempDir(), "业务.png")
	firstFailure, delivered := make(chan struct{}), make(chan struct{})
	attempts := 0
	c.convertOne = func(s BatchSpec, f File, d string, eng OcrEngine, step func(string), stop func() bool) (convertOutcome, error) {
		attempts++
		if attempts == 1 {
			return convertOutcome{}, fmt.Errorf("simulated failure")
		}
		return convertOutcome{data: []byte("OK"), pages: 1}, nil
	}
	c.SetHooks(func(status BatchTask) {
		if status.Status == "failed" {
			close(firstFailure)
			<-delivered
		}
	}, nil)
	task, e := c.Create("原任务", processSpec(), files, t.TempDir(), true, "manual")
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Start(task.ID); e != nil {
		t.Fatal(e)
	}
	select {
	case <-firstFailure:
	case <-time.After(10 * time.Second):
		close(delivered)
		t.Fatal("terminal event missing")
	}
	retry := c.RetryItem(task.ID, 0)
	close(delivered)
	if retry != nil {
		t.Fatal("terminal UI allowed retry but worker rejected it", retry)
	}
	done := waitTask(t, c, task.ID, "done")
	if done.Done != 1 || done.Items[0].Attempts != 2 {
		t.Fatal(done)
	}
}

func TestIntegrityOfficeIntermediateUsesSameOriginalTextPolicy(t *testing.T) {
	in := fixtureFile(t, t.TempDir(), "office-render.pdf", mixedFixture())
	step := func(string) {}
	single, e := officePDFPages(nil, in.Path, OfficeOptions{Output: "ofd-single"}, t.TempDir(), step, nil)
	if e != nil || len(single) != 1 || single[0].imgFormat != "PNG" {
		t.Fatal("whole visual document", e)
	}
	double, e := officePDFPages(&fakeEngine{}, in.Path, OfficeOptions{Output: "ofd-double"}, t.TempDir(), step, nil)
	if e == nil || len(double) != 0 || !strings.Contains(e.Error(), "已有文字层") {
		t.Fatal("Office double layer replaced original text", e)
	}
}
