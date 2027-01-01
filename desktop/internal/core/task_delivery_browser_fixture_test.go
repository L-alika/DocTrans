package core

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type deliveryBrowserCommand struct {
	Seq                          int
	Op, ID, Token, Version, Mode string
	IncludePaths                 bool
}

// Browser-only synthetic bridge. Real TaskCenter and actual files; native
// chooser is represented by a dedicated synthetic folder or cancellation.
func TestDeliveryBrowserFixture(t *testing.T) {
	if os.Getenv("DOCTRANS_SYNTHETIC_DELIVERY_BRIDGE") != "1" {
		t.Skip("synthetic-only browser bridge")
	}
	data, source, products, reports := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	a := deliveryTestPDF(t, source, "=档案,甲.pdf", 2)
	b := deliveryTestPDF(t, source, "档案乙.pdf", 1)
	originals := map[string][32]byte{a.Path: sha256.Sum256(mustReadScan(t, a.Path)), b.Path: sha256.Sum256(mustReadScan(t, b.Path))}
	c, e := NewTaskCenter(data)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	merged := deliveryTestRun(t, c, products, "merge", a, b)
	split := deliveryTestRun(t, c, products, "split", a)
	first, e := Convert([]File{b}, "optimize", products, func(string) {})
	if e != nil {
		t.Fatal(e)
	}
	small := b
	if first.Dir != "" {
		small = fixtureFile(t, source, "已优化.pdf", mustReadScan(t, filepath.Join(first.Dir, "optimize.pdf")))
		originals[small.Path] = sha256.Sum256(mustReadScan(t, small.Path))
	}
	gain := deliveryTestRun(t, c, products, "optimize", small)
	if gain.WholeOutcome != "no-gain" {
		t.Fatal("synthetic no-gain not reproduced")
	}
	initial := sha256.Sum256(mustReadScan(t, merged.Products[0].Path))
	var active *PDFCompareRequest
	var mu, stdout sync.Mutex
	var wg sync.WaitGroup
	pickerCancel := false
	send := func(seq int, v any, e error) {
		m := map[string]any{"seq": seq, "value": v}
		if e != nil {
			m["error"] = e.Error()
		}
		raw, err := json.Marshal(m)
		if err != nil {
			panic(err)
		}
		stdout.Lock()
		defer stdout.Unlock()
		fmt.Printf("DELIVERY_REPLY %s\n", raw)
	}
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var cmd deliveryBrowserCommand
		if e = json.Unmarshal(in.Bytes(), &cmd); e != nil {
			send(cmd.Seq, nil, e)
			continue
		}
		switch cmd.Op {
		case "Tasks":
			send(cmd.Seq, c.List(), nil)
		case "ids":
			send(cmd.Seq, map[string]string{"merge": merged.ID, "split": split.ID, "noGain": gain.ID, "reports": reports}, nil)
		case "pickerCancel":
			pickerCancel = cmd.Mode == "yes"
			send(cmd.Seq, true, nil)
		case "ReviewBatchDelivery", "ExportBatchDelivery":
			req, e := NewPDFCompareRequest(cmd.Token)
			if e != nil {
				send(cmd.Seq, nil, e)
				continue
			}
			mu.Lock()
			if active != nil {
				mu.Unlock()
				send(cmd.Seq, nil, errors.New("active operation"))
				continue
			}
			active = req
			mu.Unlock()
			skip := pickerCancel
			wg.Add(1)
			go func(cmd deliveryBrowserCommand, req *PDFCompareRequest, skip bool) {
				defer wg.Done()
				var result any
				var e error
				if cmd.Op == "ReviewBatchDelivery" {
					result, e = c.ReviewBatchDelivery(cmd.ID, req.Cancelled)
				} else if skip {
					result = DeliveryReceipt{Cancelled: true}
				} else {
					result, e = c.ExportBatchDelivery(cmd.ID, cmd.Version, reports, cmd.IncludePaths, req.Cancelled)
				}
				mu.Lock()
				active = nil
				mu.Unlock()
				send(cmd.Seq, result, e)
			}(cmd, req, skip)
		case "CancelBatchDelivery":
			mu.Lock()
			ok := active != nil && active.Cancel(cmd.Token)
			mu.Unlock()
			send(cmd.Seq, ok, nil)
		case "mutateSplit":
			e := os.Remove(split.Products[0].Path)
			p := split.Products[1].Path
			if e == nil {
				st, err := os.Stat(p)
				if err != nil {
					e = err
				} else {
					raw := mustReadScan(t, p)
					raw[10] ^= 2
					e = os.WriteFile(p, raw, 0600)
					if e == nil {
						e = os.Chtimes(p, st.ModTime(), st.ModTime())
					}
				}
			}
			send(cmd.Seq, true, e)
		case "verify":
			var e error
			for p, h := range originals {
				if sha256.Sum256(mustReadScan(t, p)) != h {
					e = errors.New("source changed")
				}
			}
			if sha256.Sum256(mustReadScan(t, merged.Products[0].Path)) != initial {
				e = errors.New("original merge output changed")
			}
			ents, err := os.ReadDir(reports)
			if err != nil {
				e = err
			}
			for _, ent := range ents {
				if ent.IsDir() || filepath.Ext(ent.Name()) != ".csv" || !bytes.HasPrefix(mustReadScan(t, filepath.Join(reports, ent.Name())), []byte{0xef, 0xbb, 0xbf}) {
					e = errors.New("non-final report in directory")
				}
			}
			send(cmd.Seq, map[string]int{"reports": len(ents), "originals": len(originals)}, e)
		default:
			send(cmd.Seq, nil, errors.New("unknown fixture command"))
		}
	}
	mu.Lock()
	if active != nil {
		active.stop.Store(true)
	}
	mu.Unlock()
	wg.Wait()
	if e = in.Err(); e != nil {
		t.Fatal(e)
	}
}
