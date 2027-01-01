package core

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"image/color"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type uxCommand struct {
	Seq            int
	Op, ID, Action string
	Index          int
	Spec           BatchSpec
}

// Synthetic only. Real TaskCenter with real tiny PDFs/images and normal converters;
// the pause hook is triggered only after an actual published product.
func TestTaskCapabilitiesBrowserFixture(t *testing.T) {
	if os.Getenv("DOCTRANS_SYNTHETIC_TASK_CAPABILITIES_BRIDGE") != "1" {
		t.Skip("synthetic only")
	}
	data, src, out := t.TempDir(), t.TempDir(), t.TempDir()
	c, err := NewTaskCenter(data)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	good := fixtureFile(t, src, "真实第一页.pdf", compareFixturePDF(t, compareFixturePage{Box: "0 0 120 100", Content: "0 g 5 5 30 30 re f"}))
	repaired := compareFixturePDF(t, compareFixturePage{Box: "0 0 160 140", Content: "0 g 9 9 35 35 re f"})
	bad := fixtureFile(t, src, "损坏第二份.pdf", corruptSameSizePDF(repaired))
	merge := deliveryTestRun(t, c, out, "merge", good, bad)
	if merge.Status != "failed" || merge.Failed != 2 || len(merge.Products) != 0 {
		t.Fatalf("initial merge not failed: %+v", merge)
	}
	broken := File{Kind: "图片", Path: filepath.Join(src, "坏图.png")}
	if err := os.WriteFile(broken.Path, []byte("not a png"), 0600); err != nil {
		t.Fatal(err)
	}
	inf, err := os.Stat(broken.Path)
	if err != nil {
		t.Fatal(err)
	}
	broken.Size = inf.Size()
	fill := func(x, y int) color.NRGBA { return color.NRGBA{R: uint8(x * 3), G: uint8(y * 2), B: 180, A: 255} }
	one := writePNG(t, src, "已完成.png", 20, 30, fill)
	two := writePNG(t, src, "仍待办理.png", 24, 32, fill)
	originals := map[string][32]byte{}
	for _, f := range []File{good, bad, broken, one, two} {
		originals[f.Path] = sha256.Sum256(mustReadScan(t, f.Path))
	}
	live, err := c.Create("中途暂停夹具", processSpec(), []File{broken, one, two}, out, false, "manual")
	if err != nil {
		t.Fatal(err)
	}
	queued, err := c.Create("重启后待继续", processSpec(), []File{two}, out, false, "manual")
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	c.SetHooks(nil, func(path string) {
		once.Do(func() {
			if e := c.Control(live.ID, "pause"); e != nil {
				t.Error(e)
			}
		})
	})
	if err = c.Start(live.ID); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(10 * time.Second)
	var paused BatchTask
	for time.Now().Before(until) {
		paused, _ = c.Get(live.ID)
		if paused.Status == "paused" && paused.Done == 1 && paused.Failed == 1 && paused.Pending == 1 && paused.Running == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if paused.Status != "paused" || paused.Done != 1 || paused.Failed != 1 || paused.Pending != 1 || paused.Running != 0 {
		t.Fatalf("bad paused %+v", paused)
	}
	first := paused.Items[1].OutputPath
	firstSHA := sha256.Sum256(mustReadScan(t, first))
	st, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	firstTime := st.ModTime()
	ix, err := NewFulltextIndex(data)
	if err != nil {
		t.Fatal(err)
	}
	coordinator := NewExitCoordinator(c, nil, ix)
	var closing BatchTask
	var closingFirst string
	var closingSHA [32]byte
	var closingTime time.Time
	var createdID string
	releaseWorker := make(chan struct{})
	workerHeld, indexHeld := false, false
	defer func() {
		if workerHeld {
			close(releaseWorker)
		}
		if indexHeld {
			ix.mu.Unlock()
		}
		coordinator.ContinueUsing()
	}()
	send := func(seq int, v any, e error) {
		m := map[string]any{"seq": seq, "value": v}
		if e != nil {
			m["error"] = e.Error()
		}
		b, e := json.Marshal(m)
		if e != nil {
			t.Fatal(e)
		}
		fmt.Printf("UX_REPLY %s\n", b)
	}
	s := bufio.NewScanner(os.Stdin)
	for s.Scan() {
		var q uxCommand
		if e := json.Unmarshal(s.Bytes(), &q); e != nil {
			t.Fatal(e)
		}
		switch q.Op {
		case "ids":
			send(q.Seq, map[string]string{"live": live.ID, "merge": merge.ID, "queued": queued.ID}, nil)
		case "ScanRows":
			send(q.Seq, []File{one, two}, nil)
		case "QueueAccepting":
			send(q.Seq, c.AcceptingTasks(), nil)
		case "Tasks":
			send(q.Seq, c.List(), nil)
		case "Create":
			spec := q.Spec
			if spec.Op == "" {
				spec = processSpec()
			}
			job, e := c.Create("", spec, []File{one, two}, out, false, "manual")
			if e == nil {
				e = c.Start(job.ID)
				if e == nil {
					createdID = job.ID
				}
			}
			send(q.Seq, job, e)
		case "beginClose":
			if closing.ID != "" {
				t.Fatal("duplicate fixture close")
			}
			var e error
			closing, e = c.Create("关闭等待夹具", processSpec(), []File{one, two}, out, false, "manual")
			if e != nil {
				t.Fatal(e)
			}
			// The first real image product has been published, but the hook
			// is held to make the close boundary deterministic. No watcher.
			entered := make(chan string, 1)
			var halt sync.Once
			c.SetHooks(nil, func(path string) { halt.Do(func() { entered <- path; <-releaseWorker }) })
			workerHeld = true
			if e = c.Start(closing.ID); e != nil {
				t.Fatal(e)
			}
			select {
			case closingFirst = <-entered:
			case <-time.After(6 * time.Second):
				t.Fatal("closing product did not publish")
			}
			closingSHA = sha256.Sum256(mustReadScan(t, closingFirst))
			st, e := os.Stat(closingFirst)
			if e != nil {
				t.Fatal(e)
			}
			closingTime = st.ModTime()
			ix.mu.Lock()
			indexHeld = true
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			e = coordinator.TryClose(ctx)
			cancel()
			if !errors.Is(e, ErrExitBusy) || c.AcceptingTasks() {
				t.Fatalf("unsafe close accepted: %v", e)
			}
			coordinator.ContinueUsing()
			// Persist the id outside this case, without restarting anything.
			closeID := closing.ID
			send(q.Seq, closeID, nil)
		case "releaseWorker":
			if !workerHeld {
				t.Fatal("worker already released")
			}
			close(releaseWorker)
			workerHeld = false
			exitWait(t, "worker stopped with final index still held", func() bool { return !c.AnyRunning() })
			if c.AcceptingTasks() {
				t.Fatal("gate reopened before index flush")
			}
			send(q.Seq, true, nil)
		case "releaseIndex":
			if !indexHeld {
				t.Fatal("index already released")
			}
			ix.mu.Unlock()
			indexHeld = false
			exitWait(t, "queue accepting after drain", c.AcceptingTasks)
			send(q.Seq, true, nil)
		case "verifyClosing":
			for f, h := range originals {
				if sha256.Sum256(mustReadScan(t, f)) != h {
					t.Fatal("source changed")
				}
			}
			st, e := os.Stat(closingFirst)
			if e != nil || !st.ModTime().Equal(closingTime) || sha256.Sum256(mustReadScan(t, closingFirst)) != closingSHA {
				t.Fatal("completed closing product changed")
			}
			j, ok := c.Get(createdID)
			if !ok || j.Status != "done" || j.Done != 2 || len(j.Products) != 1 || j.Products[0].Pages != 2 || taskCapabilityProductCount(t, j.OutputDir) != 1 {
				t.Fatalf("wrong manual create after close %+v", j)
			}
			send(q.Seq, map[string]any{"closedProductPreserved": true, "newProducts": 1, "newPages": 2, "originalSHA": len(originals)}, nil)
		case "Control":
			send(q.Seq, nil, c.Control(q.ID, q.Action))
		case "Retry":
			send(q.Seq, nil, c.RetryItem(q.ID, q.Index))
		case "Review":
			r, e := c.ReviewBatchDelivery(q.ID, nil)
			send(q.Seq, r, e)
		case "state":
			j, ok := c.Get(q.ID)
			c.mu.Lock()
			ctl := c.controls[q.ID]
			active := ctl != nil && ctl.started
			c.mu.Unlock()
			send(q.Seq, map[string]any{"task": j, "ok": ok, "workerOwned": active}, nil)
		case "repair":
			if sha256.Sum256(mustReadScan(t, bad.Path)) != originals[bad.Path] {
				t.Fatal("unexpected mutation before synthetic repair")
			}
			if e := os.WriteFile(bad.Path, repaired, 0600); e != nil {
				t.Fatal(e)
			}
			// This explicit QA-only command models the user repairing the known
			// synthetic corrupt source before retry; all other originals stay unchanged.
			originals[bad.Path] = sha256.Sum256(repaired)
			send(q.Seq, true, nil)
		case "verify":
			for f, h := range originals {
				if sha256.Sum256(mustReadScan(t, f)) != h {
					t.Fatalf("original changed: %s", f)
				}
			}
			st, e := os.Stat(first)
			if e != nil || sha256.Sum256(mustReadScan(t, first)) != firstSHA || !st.ModTime().Equal(firstTime) {
				t.Fatal("completed product changed")
			}
			job, _ := c.Get(merge.ID)
			if job.Status != "done" || len(job.Products) != 1 || job.Products[0].Pages != 2 {
				t.Fatalf("bad real merge result %+v", job)
			}
			dims, e := api.PageDimsFile(job.Products[0].Path)
			if e != nil || len(dims) != 2 || dims[0].Width != 120 || dims[0].Height != 100 || dims[1].Width != 160 || dims[1].Height != 140 {
				t.Fatalf("incorrect physical page order %+v %v", dims, e)
			}
			n := taskCapabilityProductCount(t, job.OutputDir)
			if n != 1 {
				t.Fatalf("unexpected product count %d", n)
			}
			psha := fmt.Sprintf("%x", sha256.Sum256(mustReadScan(t, job.Products[0].Path)))
			if psha != job.Products[0].SHA256 {
				t.Fatal("published product digest mismatch")
			}
			send(q.Seq, map[string]any{"originals": len(originals), "preservedProduct": true, "mergeProducts": n, "mergeSHA256": psha, "orderedPages": len(dims)}, nil)
		default:
			t.Fatalf("forbidden op: %s", q.Op)
		}
	}
	if e := s.Err(); e != nil {
		t.Fatal(e)
	}
}
