package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A page number is useful only if it still opens the matching page after
// users reorder, rotate, or remove pages. Blank pages count as positions.
func TestEditedSearchablePDFKeepsSearchPageNumbers(t *testing.T) {
	dir := t.TempDir()
	src := writeDoubleLayerPDF(t, dir, "翻页前.pdf", sampleOcrPage("ALPHA 档案原件"), sampleOcrPage(), sampleOcrPage("BRAVO 付款记录"), sampleOcrPage("DELTA 区分标记"), sampleOcrPage("X OMIT 删除"))
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := sha256.Sum256(data)
	q := Queue{jobs: []*Job{{state: State{ID: 1, Status: "done"}, files: []File{{Path: src, Size: int64(len(data))}}}}}
	w := httptest.NewRecorder()
	q.Preview(w, httptest.NewRequest("GET", "/preview/1", nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	out, e := q.Export(1, w.Header().Get("X-Document"), []Edit{{4, 0}, {2, 90}, {3, 0}, {1, 180}}, dir)
	if e != nil {
		t.Fatal(e)
	}
	ix, e := NewFulltextIndex(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	result, e := ix.IndexDir(out.Dir, nil)
	if e != nil || result.Failed != 0 || result.Indexed != 1 {
		t.Fatal(result, e)
	}
	ix, e = NewFulltextIndex(ix.dir)
	if e != nil {
		t.Fatal(e)
	}
	if s := ix.Stats(); s.Pages != 4 {
		t.Errorf("expected 4 source positions including one blank, got %d", s.Pages)
	}
	for _, tc := range []struct {
		q string
		p int
	}{{"DELTA", 1}, {"付款记录", 3}, {"ALPHA", 4}, {"OMIT", 0}} {
		r := ix.Search(tc.q, 10)
		if tc.p == 0 {
			if r.Total != 0 {
				t.Errorf("removed term returned: %+v", r)
			}
			continue
		}
		if r.Total != 1 || len(r.Hits) != 1 || r.Hits[0].Page != tc.p {
			t.Errorf("keyword %q must point to page %d, got %+v", tc.q, tc.p, r)
		}
	}
	b, e := os.ReadFile(src)
	if e != nil || sha256.Sum256(b) != fingerprint {
		t.Fatal("source changed", e)
	}
	if out.Pages != 4 {
		t.Fatal("unexpected output", out)
	}
}

func TestIndexFilePageMapIncludesEveryBlankPage(t *testing.T) {
	sequence := []ocrPage{sampleOcrPage(), sampleOcrPage("LEFT 左方"), sampleOcrPage(), sampleOcrPage(), sampleOcrPage("RIGHT 校验词"), sampleOcrPage()}
	pdf, e := buildDoubleLayerPDF(sequence)
	if e != nil {
		t.Fatal(e)
	}
	ofd, e := buildOFD(ocrPagesToOfd(sequence))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		ext string
		b   []byte
	}{{".pdf", pdf}, {".ofd", ofd}} {
		t.Run(tc.ext, func(t *testing.T) {
			in, cache := t.TempDir(), t.TempDir()
			path := filepath.Join(in, "待查"+tc.ext)
			refreshWrite(t, path, tc.b)
			ix := refreshNew(t, cache)
			if r, e := ix.IndexDir(in, nil); e != nil || r.Indexed != 1 {
				t.Fatal(r, e)
			}
			ix = refreshNew(t, cache)
			if n := ix.Stats().Pages; n != 6 {
				t.Errorf("including first, adjoining and last blank pages: got %d", n)
			}
			for _, want := range []struct {
				q string
				p int
			}{{"左方", 2}, {"校验词", 5}} {
				r := ix.Search(want.q, 10)
				if r.Total != 1 || r.Hits[0].Page != want.p || r.Hits[0].PageUnverified {
					t.Fatalf("expected page %d; got %+v", want.p, r)
				}
				hit := r.Hits[0]
				if string([]rune(hit.Snippet)[hit.MatchStart:hit.MatchStart+hit.MatchLength]) != want.q {
					t.Fatalf("highlight %+v", hit)
				}
			}
			// Downgrade only the persisted page map; even an existing correct content digest
			// does not validate positions created by an older extractor.
			idx := filepath.Join(cache, "fulltext-index.json")
			raw, e := os.ReadFile(idx)
			if e != nil {
				t.Fatal(e)
			}
			var old indexStore
			if e = json.Unmarshal(raw, &old); e != nil {
				t.Fatal(e)
			}
			d := old.Docs[0]
			d.Pages = []string{"旧片段 校验词"}
			d.PageMapVersion = 0
			bytesOld, e := json.Marshal(old)
			if e != nil {
				t.Fatal(e)
			}
			refreshWrite(t, idx, bytesOld)
			ix = refreshNew(t, cache)
			h := ix.Search("校验词", 10).Hits
			if len(h) != 1 || h[0].Page != 0 || !h[0].PageUnverified || !strings.Contains(h[0].Snippet, "旧片段") || ix.Stats().UnverifiedDocs != 1 || ix.Stats().Pages != 0 {
				t.Fatalf("legacy page fabricated: %+v %+v", h, ix.Stats())
			}
			if r, e := ix.IndexDir(in, nil); e != nil || r.Indexed != 1 || r.Skipped != 0 {
				t.Fatal(r, e)
			}
			ix = refreshNew(t, cache)
			h = ix.Search("校验词", 10).Hits
			if len(h) != 1 || h[0].Page != 5 || h[0].PageUnverified || ix.Stats().Pages != 6 || ix.Stats().UnverifiedDocs != 0 {
				t.Fatal("page map not regenerated", h, ix.Stats())
			}
			if r, e := ix.IndexDir(in, nil); e != nil || r.Skipped != 1 {
				t.Fatal(r, e)
			}
			if b, e := os.ReadFile(path); e != nil || !bytes.Equal(b, tc.b) {
				t.Fatal("source changed", e)
			}
		})
	}
}

func TestIndexUnreadableOFDPageDoesNotPublishPartialResult(t *testing.T) {
	out, e := buildOFD(ocrPagesToOfd([]ocrPage{sampleOcrPage("卷宗甲方"), sampleOcrPage("不能返回残缺正文"), sampleOcrPage("卷宗乙方")}))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		name, member string
		edit         func(string) string
	}{
		{"missing page file", "Doc_0/Document.xml", func(s string) string {
			return strings.Replace(s, "Pages/Page_1/Content.xml", "Pages/Page_1/Missing.xml", 1)
		}},
		{"missing declared location", "Doc_0/Document.xml", func(s string) string { return strings.Replace(s, ` BaseLoc="Pages/Page_1/Content.xml"`, "", 1) }},
		{"truncated page even after text", "Doc_0/Pages/Page_1/Content.xml", func(s string) string { return strings.TrimSuffix(s, "</ofd:Page>") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, cache := t.TempDir(), t.TempDir()
			path := filepath.Join(dir, "档.ofd")
			refreshWrite(t, path, out)
			ix := refreshNew(t, cache)
			if r, e := ix.IndexDir(dir, nil); e != nil || r.Indexed != 1 {
				t.Fatal(r, e)
			}
			broken := mutateOFDMember(t, out, tc.member, tc.edit)
			refreshWrite(t, path, broken)
			r, e := ix.IndexDir(dir, nil)
			if e != nil || r.Failed != 1 || r.Removed != 1 || r.Indexed != 0 || !strings.Contains(strings.Join(r.Errors, " "), "第 2 页") {
				t.Fatalf("%+v %v", r, e)
			}
			if ix.Stats().Docs != 0 || refreshNew(t, cache).Search("卷宗", 10).Total != 0 {
				t.Fatal("partial/stale document published")
			}
		})
	}
}

// A content stream that cannot be decoded is not evidence of a blank page.
// Exercise an ordinary truncated/corrupt transfer, retaining other readable pages.
func TestIndexUnreadablePDFPageDoesNotPublishPartialResult(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	src := writeDoubleLayerPDF(t, dir, "三页扫描.pdf", sampleOcrPage("FIRST 登记"), sampleOcrPage("MIDDLE 续期"), sampleOcrPage("LAST 归档"))
	raw, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	ix := refreshNew(t, cache)
	if r, e := ix.IndexDir(dir, nil); e != nil || r.Indexed != 1 {
		t.Fatal(r, e)
	}
	// This writer gives each page three objects (image, contents, page); its
	// second page's content stream is object 8. Keep the xref and other bytes
	// intact, but invalidate that stream's compression header.
	start := bytes.Index(raw, []byte("\n8 0 obj"))
	if start < 0 {
		t.Fatal("missing fixture content")
	}
	offset := bytes.Index(raw[start:], []byte("stream\n"))
	if offset < 0 {
		t.Fatal("missing fixture stream")
	}
	bad := bytes.Clone(raw)
	bad[start+offset+len("stream\n")] = 0
	refreshWrite(t, src, bad)
	r, e := ix.IndexDir(dir, nil)
	if e != nil || r.Failed != 1 || r.Removed != 1 || r.Indexed != 0 || !strings.Contains(strings.Join(r.Errors, " "), "第 2 页") {
		t.Errorf("failed/decode error expected, not a blank page: %+v %v", r, e)
	}
	if r := refreshNew(t, cache).Search("FIRST", 20); r.Total != 0 {
		t.Errorf("partial document indexed: %+v", r)
	}
}
