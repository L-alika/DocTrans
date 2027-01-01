package core

// Test-only IPC adapter for frontend/tests/desktop-fulltext.browser.cjs. It
// supplies the chooser and exercises the same index methods as main_windows.
// Only predetermined, temporary synthetic paths are selectable. No HTTP API.
import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestFulltextBrowserFixture(t *testing.T) {
	if os.Getenv("DOCTRANS_SYNTHETIC_SEARCH_BRIDGE") != "1" {
		t.Skip("run by desktop-fulltext.browser.cjs")
	}
	base, cache := t.TempDir(), t.TempDir()
	a, b := filepath.Join(base, "甲馆"), filepath.Join(base, "乙馆")
	off := filepath.Join(base, "暂时脱机")
	for _, dir := range []string{a, b} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	pa, pb := filepath.Join(a, "同名卷宗.ofd"), filepath.Join(b, "同名卷宗.ofd")
	makeDoc := func(term string) []byte {
		raw, err := buildOFD(ocrPagesToOfd([]ocrPage{sampleOcrPage("卷宗首页"), sampleOcrPage(term)}))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	aData, bData := makeDoc("合同 甲馆续签"), makeDoc("合同 乙馆归档")
	refreshWrite(t, pa, aData)
	refreshWrite(t, pb, bData)
	ix := refreshNew(t, cache)
	selected := a
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var q struct{ Op, Text string }
		if err := json.Unmarshal(in.Bytes(), &q); err != nil {
			t.Fatal(err)
		}
		var v any
		var err error
		switch q.Op {
		case "chooseA":
			selected = a
		case "chooseB":
			selected = b
		case "rupture":
			aData = []byte("合成：替换后不再是有效 OFD。")
			refreshWrite(t, pa, aData)
		case "disconnectB":
			err = os.Rename(b, off)
		case "reconnectB":
			err = os.Rename(off, b)
		case "markLegacy":
			// Recreate a historical file, including a content hash but no verified page map.
			ix.mu.Lock()
			for _, doc := range ix.docs {
				doc.PageMapVersion = 0
			}
			err = ix.persistLocked()
			ix.mu.Unlock()
			if err == nil {
				ix, err = NewFulltextIndex(cache)
			}
		case "restart":
			ix, err = NewFulltextIndex(cache)
		case "FulltextStats":
			v = ix.Stats()
		case "IndexFolder":
			v, err = ix.IndexDir(selected, nil)
		case "PruneFulltext":
			v, err = ix.Prune()
		case "SearchFulltext":
			v = ix.Search(q.Text, 100)
		case "ClearFulltext":
			err = ix.Clear()
		case "verify":
			for p, want := range map[string][]byte{pa: aData, pb: bData} {
				data, e := os.ReadFile(p)
				if e != nil || sha256.Sum256(data) != sha256.Sum256(want) {
					t.Fatalf("changed: %s", p)
				}
			}
			v = "source hashes unchanged"
		default:
			t.Fatalf("unknown fixture operation %s", q.Op)
		}
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		raw, err := json.Marshal(map[string]any{"value": v, "error": msg})
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println("FULLTEXT_REPLY " + string(raw))
	}
	if err := in.Err(); err != nil {
		t.Fatal(err)
	}
}
