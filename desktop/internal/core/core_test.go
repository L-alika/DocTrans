package core

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScan(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if e := os.WriteFile(p, []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
		return p
	}
	p := write("a.PDF", "%PDF-1.4")
	write("b.docx", "test")
	write("c.txt", "skip")
	write("empty.pdf", "")
	f, e := os.Create(filepath.Join(dir, "d.png"))
	if e != nil {
		t.Fatal(e)
	}
	if e = png.Encode(f, image.NewRGBA(image.Rect(0, 0, 7, 9))); e != nil {
		t.Fatal(e)
	}
	f.Close()
	s := new(Scanner)
	scan := func(hits int) *Job {
		j := &Job{state: State{ByKind: map[string]int{}}}
		s.Scan(j, []string{dir, p, p + "-missing"})
		v := j.snapshot()
		if v.Count != 3 || v.Skipped != 3 || v.Errors != 1 || v.Hits != hits || v.ByKind["PDF"] != 1 || j.files[2].Detail != "7 × 9" {
			t.Fatal(v)
		}
		return j
	}
	scan(0)
	scan(3)
	write("a.PDF", "bad")
	if scan(2).files[0].Detail == "PDF" {
		t.Fatal("stale cache")
	}
	s.Clear()
	scan(0)
}
func TestQueue(t *testing.T) {
	q := NewQueue()
	defer q.Close()
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan bool, 1)
	id, _ := q.Submit("one", func(j *Job) { close(started); <-release; finished <- j.ready() })
	<-started
	other, _ := q.Submit("two", func(*Job) { t.Error("cancelled job ran") })
	check := func(id int, a string) {
		if e := q.Control(id, a); e != nil {
			t.Fatal(e)
		}
	}
	check(other, "cancel")
	check(id, "pause")
	check(id, "resume")
	check(id, "pause")
	close(release)
	check(id, "cancel")
	if <-finished {
		t.Fatal("cancel ignored")
	}
	check(id, "remove")
	d := t.TempDir()
	for i := 0; i < 101; i++ {
		if e := os.WriteFile(filepath.Join(d, fmt.Sprint(i)+".pdf"), []byte("%PDF-"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	last, _ := q.Submit("three", func(j *Job) { new(Scanner).Scan(j, []string{d}) })
	deadline := time.Now().Add(3 * time.Second)
	for q.States()[1].Status != "done" {
		if time.Now().After(deadline) {
			t.Fatal("timeout")
		}
		time.Sleep(time.Millisecond)
	}
	if len(q.Page(last, 0)) != 100 || len(q.Page(last, 100)) != 1 || len(q.Page(last, -1)) != 0 {
		t.Fatal("pagination")
	}
	q.Close()
	if _, e := q.Submit("late", nil); e == nil {
		t.Fatal("closed")
	}
}
func TestSettings(t *testing.T) {
	dir := t.TempDir()
	v := Settings{"archive", true}
	if e := Save(dir, v); e != nil {
		t.Fatal(e)
	}
	if got, e := Load(dir); e != nil || got != v {
		t.Fatal(got, e)
	}
	if Save(dir, Settings{}) == nil {
		t.Fatal("invalid mode accepted")
	}
}
