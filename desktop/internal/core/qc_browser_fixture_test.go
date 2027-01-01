package core

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

type qcBrowserCommand struct {
	Op         string
	ID, Offset int
	Options    QcOptions
}

// Opt-in Go fixture for the production Vue -> Wails-shaped bridge test.
// The picker chooses only generated files; real Scanner, Queue and RunQc
// perform all scan and report work. There is no listener/network service.
func TestQcBrowserFixture(t *testing.T) {
	if os.Getenv("DOCTRANS_SYNTHETIC_QC_BRIDGE") != "1" {
		t.Skip("test-only synthetic bridge")
	}
	src := t.TempDir()
	out := t.TempDir()
	files := qcVisibleInputs(t, src)
	// Pick through the same scanner/queue as App.start. Bad-file isolation
	// is independently verified in the Go test; select just valid PDFs here.
	selected := []string{files[0].Path, files[1].Path}
	q := NewQueue()
	defer q.Close()
	scan := &Scanner{}
	initial := map[string][32]byte{}
	for _, f := range files {
		data, e := os.ReadFile(f.Path)
		if e != nil {
			t.Fatal(e)
		}
		initial[f.Path] = sha256.Sum256(data)
	}
	var report QcReport
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var cmd qcBrowserCommand
		var value any
		err := json.Unmarshal(in.Bytes(), &cmd)
		if err == nil {
			switch cmd.Op {
			case "Pick":
				value, err = q.Submit("合成质检档案", func(j *Job) { scan.Scan(j, selected) })
			case "Tasks":
				value = q.States()
			case "Page":
				value = q.Page(cmd.ID, cmd.Offset)
			case "RunQc":
				var items []File
				items, err = q.Inputs(cmd.ID)
				if err == nil {
					report, err = RunQc(items, cmd.Options, out, func(string) {}, nil)
					value = report
				}
			case "verify":
				value = "source hashes unchanged"
				for path, hash := range initial {
					data, e := os.ReadFile(path)
					if e != nil || sha256.Sum256(data) != hash {
						err = errors.New("source hash changed")
						break
					}
				}
			case "csv":
				var data []byte
				data, err = os.ReadFile(filepath.Join(report.Dir, "质检报告.csv"))
				value = string(data)
			case "fixture": // only test-controlled scratch paths for independent render readback
				value = struct{ Path, ReadbackDir string }{selected[0], out}
			default:
				err = errors.New("unknown synthetic operation")
			}
		}
		msg := map[string]any{"value": value}
		if err != nil {
			msg["error"] = err.Error()
		}
		b, e := json.Marshal(msg)
		if e != nil {
			t.Fatal(e)
		}
		fmt.Printf("QC_REPLY %s\n", b)
	}
	if e := in.Err(); e != nil {
		t.Fatal(e)
	}
}
