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

type compareFixtureCommand struct {
	Seq, ID, Offset, Start, Position, Index, Delta int
	Op, Mode, Expected, Version, Token             string
}
type compareFixtureEvent struct {
	Token           string
	Position, Total int
}

// Opt-in stdin fixture maps real Scanner, Queue and comparison functions
// to the native method arguments; no listener or real chooser.
func TestPDFCompareBrowserFixture(t *testing.T) {
	if os.Getenv("DOCTRANS_SYNTHETIC_COMPARE_BRIDGE") != "1" {
		t.Skip("synthetic test-only bridge")
	}
	dir := t.TempDir()
	input := comparisonFixtures(t, dir)
	original := map[string][32]byte{}
	remember := func(f File) {
		b, e := os.ReadFile(f.Path)
		if e != nil {
			t.Fatal(e)
		}
		original[f.Path] = sha256.Sum256(b)
	}
	for _, f := range input {
		remember(f)
	}
	manyPages := make([]compareFixturePage, 102)
	for i := range manyPages {
		manyPages[i] = compareFixturePage{Box: "0 0 72 72", Content: "0 g 12 12 40 40 re f"}
	}
	manyBytes := compareFixturePDF(t, manyPages...)
	many := []File{fixtureFile(t, dir, "多页基准.pdf", manyBytes), fixtureFile(t, dir, "多页待核对.pdf", manyBytes)}
	for _, f := range many {
		remember(f)
	}
	slowPages := make([]compareFixturePage, 84)
	for i := range slowPages {
		slowPages[i] = compareFixturePage{Box: "0 0 700 700", Content: "0 g 12 12 40 40 re f"}
	}
	slowBytes := compareFixturePDF(t, slowPages...)
	slow := []File{fixtureFile(t, dir, "长基准.pdf", slowBytes), fixtureFile(t, dir, "长待核对.pdf", slowBytes)}
	for _, f := range slow {
		remember(f)
	}
	odd := fixtureFile(t, dir, "非PDF.docx", []byte("fixture only"))
	remember(odd)
	q := NewQueue()
	defer q.Close()
	scan := &Scanner{}
	mode := "pair"
	var mutex sync.Mutex
	var active *PDFCompareRequest
	var wg sync.WaitGroup
	var output sync.Mutex
	send := func(prefix string, msg any) {
		b, e := json.Marshal(msg)
		if e != nil {
			panic(e)
		}
		output.Lock()
		defer output.Unlock()
		fmt.Printf("%s %s\n", prefix, b)
	}
	reply := func(seq int, v any, e error) {
		msg := map[string]any{"seq": seq, "value": v}
		if e != nil {
			msg["error"] = e.Error()
		}
		send("COMPARE_REPLY", msg)
	}
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var cmd compareFixtureCommand
		if e := json.Unmarshal(in.Bytes(), &cmd); e != nil {
			reply(cmd.Seq, nil, e)
			continue
		}
		switch cmd.Op {
		case "pickMode":
			mode = cmd.Mode
			reply(cmd.Seq, true, nil)
		case "Pick":
			var files []File
			switch mode {
			case "one":
				files = input[:1]
			case "mixed":
				files = []File{input[0], odd}
			case "three":
				files = []File{input[0], input[1], many[0]}
			case "many":
				files = many
			case "slow":
				files = slow
			default:
				files = input
			}
			paths := []string{}
			for _, f := range files {
				paths = append(paths, f.Path)
			}
			id, e := q.Submit("合成对比", func(j *Job) { scan.Scan(j, paths) })
			reply(cmd.Seq, id, e)
		case "Tasks":
			reply(cmd.Seq, q.States(), nil)
		case "Page":
			reply(cmd.Seq, q.Page(cmd.ID, cmd.Offset), nil)
		case "Move":
			reply(cmd.Seq, true, q.Move(cmd.ID, cmd.Index, cmd.Delta))
		case "RunPDFComparison", "PreviewPDFComparison":
			request, e := NewPDFCompareRequest(cmd.Token)
			if e != nil {
				reply(cmd.Seq, nil, e)
				continue
			}
			mutex.Lock()
			if active != nil {
				mutex.Unlock()
				reply(cmd.Seq, nil, errors.New("active operation"))
				continue
			}
			active = request
			mutex.Unlock()
			wg.Add(1)
			go func(cmd compareFixtureCommand, r *PDFCompareRequest) {
				defer wg.Done()
				files, e := q.Inputs(cmd.ID)
				var result any
				if e == nil {
					if cmd.Op == "RunPDFComparison" {
						result, e = ComparePDFSegment(files, cmd.Start, cmd.Expected, func(p, n int) { send("COMPARE_PROGRESS", compareFixtureEvent{cmd.Token, p, n}) }, r.Cancelled)
					}
					if cmd.Op == "PreviewPDFComparison" {
						result, e = PDFComparisonPage(files, cmd.Version, cmd.Position, r.Cancelled)
					}
				}
				mutex.Lock()
				active = nil
				mutex.Unlock()
				reply(cmd.Seq, result, e)
			}(cmd, request)
		case "CancelPDFComparison":
			mutex.Lock()
			accepted := active != nil && active.Cancel(cmd.Token)
			mutex.Unlock()
			reply(cmd.Seq, accepted, nil)
		case "fixtures":
			reply(cmd.Seq, map[string]string{"base": input[0].Path, "candidate": input[1].Path, "readback": t.TempDir()}, nil)
		case "mutate":
			f := input[1]
			data, e := os.ReadFile(f.Path)
			stat, err := os.Stat(f.Path)
			if e != nil || err != nil {
				reply(cmd.Seq, nil, errors.New("synthetic fixture missing"))
				continue
			}
			updated := bytes.Replace(data, []byte("Archive sample 123"), []byte("Archive sample 987"), 1)
			if bytes.Equal(updated, data) || len(updated) != len(data) {
				reply(cmd.Seq, nil, errors.New("synthetic replacement invalid"))
				continue
			}
			e = os.WriteFile(f.Path, updated, 0600)
			if e == nil {
				e = os.Chtimes(f.Path, stat.ModTime(), stat.ModTime())
			}
			if e == nil {
				original[f.Path] = sha256.Sum256(updated)
			}
			reply(cmd.Seq, true, e)
		case "verify":
			e := error(nil)
			for p, h := range original {
				data, err := os.ReadFile(p)
				if err != nil || sha256.Sum256(data) != h {
					e = errors.New("fixture hash changed unexpectedly")
					break
				}
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != len(original) {
				e = errors.New("unexpected result files")
			}
			for _, entry := range entries {
				if entry.IsDir() || original[filepath.Join(dir, entry.Name())] == ([32]byte{}) {
					e = errors.New("unexpected source-directory write")
				}
			}
			reply(cmd.Seq, "source hashes and directory contents verified", e)
		default:
			reply(cmd.Seq, nil, errors.New("unknown test operation"))
		}
	}
	mutex.Lock()
	if active != nil {
		active.stop.Store(true)
	}
	mutex.Unlock()
	wg.Wait()
	if err := in.Err(); err != nil {
		t.Fatal(err)
	}
}
