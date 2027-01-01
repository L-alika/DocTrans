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

type scanCompressionCommand struct {
	Seq, ID, Offset                   int
	Op, Mode, Version, Quality, Token string
}

// Test-only stdin RPC emulates native file/directory chooser with synthetic
// files. The Scanner/Queue and every compression operation are real Go code.
func TestScanCompressionBrowserFixture(t *testing.T) {
	if os.Getenv("DOCTRANS_SYNTHETIC_SCAN_BRIDGE") != "1" {
		t.Skip("synthetic-only bridge")
	}
	dir, output := t.TempDir(), t.TempDir()
	big := scanFixtureJPEG(t, 2000, 2800, 100, false)
	small := scanFixtureJPEG(t, 180, 250, 50, true)
	large := scanFixturePDF(t, "", scanFixturePage{Image: big})
	input := map[string]File{
		"normal": fixtureFile(t, dir, "扫描资料.pdf", large),
		"stale":  fixtureFile(t, dir, "待复核.pdf", large),
		"tiny":   fixtureFile(t, dir, "已压缩.pdf", scanFixturePDF(t, "", scanFixturePage{Image: small})),
		"ocr":    fixtureFile(t, dir, "已有OCR.pdf", scanFixturePDF(t, "", scanFixturePage{Image: small, Content: "q 595.28 0 0 841.89 0 0 cm /Scan Do Q BT /F1 10 Tf 3 Tr (OCR TEXT) Tj ET", Resources: "/Font << /F1 3 0 R >>"})),
	}
	hashes := map[string][32]byte{}
	for _, f := range input {
		hashes[f.Path] = sha256.Sum256(mustReadScan(t, f.Path))
	}
	q := NewQueue()
	defer q.Close()
	scanner := &Scanner{}
	mode := "normal"
	pickerCancel := false
	var opMu, stdout sync.Mutex
	var active *PDFCompareRequest
	var wg sync.WaitGroup
	send := func(prefix string, v any) {
		b, e := json.Marshal(v)
		if e != nil {
			panic(e)
		}
		stdout.Lock()
		defer stdout.Unlock()
		fmt.Printf("%s %s\n", prefix, b)
	}
	reply := func(seq int, v any, e error) {
		m := map[string]any{"seq": seq, "value": v}
		if e != nil {
			m["error"] = e.Error()
		}
		send("SCAN_REPLY", m)
	}
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var cmd scanCompressionCommand
		if e := json.Unmarshal(in.Bytes(), &cmd); e != nil {
			reply(cmd.Seq, nil, e)
			continue
		}
		switch cmd.Op {
		case "pickMode":
			mode = cmd.Mode
			reply(cmd.Seq, true, nil)
		case "pickerCancel":
			pickerCancel = cmd.Mode == "yes"
			reply(cmd.Seq, true, nil)
		case "Pick":
			paths := []string{input[mode].Path}
			if mode == "two" {
				paths = []string{input["normal"].Path, input["tiny"].Path}
			}
			id, e := q.Submit("合成扫描", func(j *Job) { scanner.Scan(j, paths) })
			reply(cmd.Seq, id, e)
		case "Tasks":
			reply(cmd.Seq, q.States(), nil)
		case "Page":
			reply(cmd.Seq, q.Page(cmd.ID, cmd.Offset), nil)
		case "InspectScanCompression", "CompressScanPDF":
			r, e := NewPDFCompareRequest(cmd.Token)
			if e != nil {
				reply(cmd.Seq, nil, e)
				continue
			}
			opMu.Lock()
			if active != nil {
				opMu.Unlock()
				reply(cmd.Seq, nil, errors.New("active operation"))
				continue
			}
			active = r
			opMu.Unlock()
			skipPicker := pickerCancel
			wg.Add(1)
			go func(cmd scanCompressionCommand, r *PDFCompareRequest, disconnect bool) {
				defer wg.Done()
				files, e := q.Inputs(cmd.ID)
				var result any
				if e == nil && len(files) != 1 {
					e = errors.New("one PDF required")
				}
				if e == nil {
					step := func(message string) { send("SCAN_STEP", map[string]string{"Token": cmd.Token, "Message": message}) }
					if cmd.Op == "InspectScanCompression" {
						result, e = InspectScanCompression(files[0], step, r.Cancelled)
					} else if disconnect {
						result = ScanCompressionResult{Cancelled: true}
					} else {
						result, e = CompressScanPDF(files[0], cmd.Version, cmd.Quality, output, step, r.Cancelled)
					}
				}
				opMu.Lock()
				active = nil
				opMu.Unlock()
				reply(cmd.Seq, result, e)
			}(cmd, r, skipPicker)
		case "CancelScanCompression":
			opMu.Lock()
			accepted := active != nil && active.Cancel(cmd.Token)
			opMu.Unlock()
			reply(cmd.Seq, accepted, nil)
		case "mutate":
			f := input["stale"]
			b := mustReadScan(t, f.Path)
			st, e := os.Stat(f.Path)
			if e == nil {
				changed := bytes.Replace(b, []byte("/BaseFont /Helvetica"), []byte("/BaseFont /CourierXX"), 1)
				if len(changed) != len(b) || bytes.Equal(changed, b) {
					e = errors.New("mutation not equal size")
				} else if e = os.WriteFile(f.Path, changed, 0600); e == nil {
					e = os.Chtimes(f.Path, st.ModTime(), st.ModTime())
					hashes[f.Path] = sha256.Sum256(changed)
				}
			}
			reply(cmd.Seq, true, e)
		case "verify":
			var e error
			for f, h := range hashes {
				if sha256.Sum256(mustReadScan(t, f)) != h {
					e = errors.New("source changed")
				}
			}
			a, _ := os.ReadDir(dir)
			if len(a) != len(hashes) {
				e = errors.New("unexpected source-directory output")
			}
			entries, err := os.ReadDir(output)
			if err != nil {
				e = err
			}
			for _, ent := range entries {
				items, err := os.ReadDir(filepath.Join(output, ent.Name()))
				if !ent.IsDir() || err != nil || len(items) != 1 || items[0].Name() != "scan-compressed.pdf" {
					e = errors.New("unexpected/partial output")
				}
			}
			reply(cmd.Seq, map[string]int{"copies": len(entries), "originals": len(hashes)}, e)
		default:
			reply(cmd.Seq, nil, errors.New("unknown test command"))
		}
	}
	opMu.Lock()
	if active != nil {
		active.stop.Store(true)
	}
	opMu.Unlock()
	wg.Wait()
	if e := in.Err(); e != nil {
		t.Fatal(e)
	}
}
