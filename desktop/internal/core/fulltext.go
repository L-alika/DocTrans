package core

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Full-text search (stage 9) over the text layer of double-layer PDF
// and OFD products, with a local JSON index in the user data directory
// (fulltext-index.json) instead of a heavyweight engine like the old
// Lucene setup. The index stores per-page text; search is a substring
// scan, which is exact for Chinese keywords and fast enough for a
// desktop archive (thousands of pages scan in milliseconds). Updates
// are incremental: unchanged bytes need not be extracted again,
// changed files re-extracted, and entries whose file disappeared are
// pruned.
//
// PDF indexing walks the actual PDF page tree through the already-bundled
// offline engine, never inferring page numbers from object streams. OFD
// follows its declared page list. Unreadable pages invalidate the result;
// readable pages with no text still occupy their original position.
type indexDoc struct {
	Path           string
	Name           string
	Size           int64
	ModUnixNano    int64
	Pages          []string
	IndexedAt      string
	PageMapVersion int    `json:",omitempty"`
	ContentSHA256  string `json:",omitempty"` // missing on older indexes; upgrade on the next scan
}

type FulltextIndex struct {
	dir string
	mu  sync.Mutex
	// Keys follow platform path semantics; Path retains its original spelling.
	docs map[string]*indexDoc
	now  func() string
	// Deferred persistence for the per-product auto-index hook.
	dirty       int
	lastPersist time.Time
}

type indexStore struct {
	Version int
	Docs    []*indexDoc
}

func NewFulltextIndex(dir string) (*FulltextIndex, error) {
	ix := &FulltextIndex{dir: dir, docs: map[string]*indexDoc{},
		now: func() string { return nowStamp() }}
	data, err := os.ReadFile(filepath.Join(dir, "fulltext-index.json"))
	if os.IsNotExist(err) {
		return ix, nil
	}
	if err != nil {
		return nil, err
	}
	var store indexStore
	if err := json.Unmarshal(data, &store); err != nil {
		return nil, fmt.Errorf("fulltext-index.json 无法读取，请备份后检查：%w", err)
	}
	for _, d := range store.Docs {
		if d != nil && d.Path != "" {
			ix.docs[indexPathKey(d.Path)] = d
		}
	}
	return ix, nil
}

func (ix *FulltextIndex) persistLocked() error {
	if err := os.MkdirAll(ix.dir, 0700); err != nil {
		return err
	}
	docs := make([]*indexDoc, 0, len(ix.docs))
	for _, d := range ix.docs {
		docs = append(docs, d)
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i].Path < docs[j].Path })
	f, err := os.CreateTemp(ix.dir, "fulltext-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(indexStore{Version: 1, Docs: docs}); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(ix.dir, "fulltext-index.json")); err != nil {
		return err
	}
	ix.dirty = 0
	ix.lastPersist = time.Now()
	return nil
}

type FulltextStats struct {
	UnverifiedDocs int `json:",omitempty"`
	Docs           int
	Pages          int
	Chars          int
}

func (ix *FulltextIndex) Stats() FulltextStats {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	var s FulltextStats
	s.Docs = len(ix.docs)
	for _, d := range ix.docs {
		if d.PageMapVersion == currentPageMap {
			s.Pages += len(d.Pages)
		} else {
			s.UnverifiedDocs++
		}
		for _, p := range d.Pages {
			s.Chars += utf8.RuneCountInString(p)
		}
	}
	return s
}

type IndexResult struct {
	Indexed int
	Skipped int // unchanged, or unsupported type
	Failed  int
	Removed int
	Message string
	Errors  []string
}

func indexableExt(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".pdf" || ext == ".ofd"
}

// extractIndexPages decodes the same bytes that were fingerprinted.
func extractIndexPages(path string, data []byte) ([]string, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ofd":
		return extractOfdText(data)
	case ".pdf":
		return extractPdfText(data)
	}
	return nil, errors.New("仅支持索引 PDF 和 OFD")
}

const maxPageRunes = 200000

// IndexFiles incrementally indexes the given PDF/OFD files and
// persists the index before returning.
func (ix *FulltextIndex) IndexFiles(paths []string, step func(string)) IndexResult {
	return ix.indexFiles(paths, step, true)
}

// IndexFilesDeferred is IndexFiles for the task auto-index hook:
// persistence is coalesced so a large batch does not rewrite the
// whole index per product. Call Flush on shutdown.
func (ix *FulltextIndex) IndexFilesDeferred(paths []string) IndexResult {
	return ix.indexFiles(paths, nil, false)
}

// Flush persists any deferred index changes.
func (ix *FulltextIndex) Flush() error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.dirty == 0 {
		return nil
	}
	return ix.persistLocked()
}

func appendCapped(list []string, s string) []string {
	if len(list) < 10 {
		return append(list, s)
	}
	return list
}

type SearchHit struct {
	Path           string
	Name           string
	Page           int  // 1-based for verified text; zero for unknown or filename-only matches
	PageUnverified bool `json:",omitempty"`
	Snippet        string
	MatchStart     int // rune offset of the match inside Snippet
	MatchLength    int // rune length of the match
	Count          int // occurrences on this page
}

type SearchResult struct {
	Hits    []SearchHit
	Total   int
	Message string
}

var quotedRe = regexp.MustCompile(`"([^"]+)"|“([^”]+)”`)

// parseQuery splits a query into required terms: quoted phrases stay
// whole, the rest splits on whitespace. All terms must occur on the
// same page (AND semantics, like the old full-text search).
func parseQuery(query string) []string {
	var terms []string
	rest := quotedRe.ReplaceAllStringFunc(query, func(m string) string {
		sub := quotedRe.FindStringSubmatch(m)
		phrase := sub[1]
		if phrase == "" {
			phrase = sub[2]
		}
		if phrase = strings.TrimSpace(phrase); phrase != "" {
			terms = append(terms, phrase)
		}
		return " "
	})
	for _, w := range strings.Fields(rest) {
		terms = append(terms, w)
	}
	return terms
}

// Search finds pages containing every query term. Latin matching is
// case-insensitive; Chinese matches as an exact substring. Results
// are ordered by occurrence count, then path and page.
func (ix *FulltextIndex) Search(query string, limit int) SearchResult {
	terms := parseQuery(query)
	if len(terms) == 0 {
		return SearchResult{Message: "请输入关键词"}
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	lowerTerms := make([]string, len(terms))
	for i, t := range terms {
		lowerTerms[i] = strings.ToLower(t)
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	var hits []SearchHit
	for _, doc := range ix.docs {
		docHits := 0
		for pi, page := range doc.Pages {
			lower := strings.ToLower(page)
			count := 0
			ok := true
			for _, lt := range lowerTerms {
				n := strings.Count(lower, lt)
				if n == 0 {
					ok = false
					break
				}
				count += n
			}
			if !ok {
				continue
			}
			docHits++
			hits = append(hits, makeHit(doc, pi+1, page, terms[0], count))
		}
		if docHits == 0 {
			// Filename fallback, as the old index also searched names.
			lowerName := strings.ToLower(doc.Name)
			ok := true
			for _, lt := range lowerTerms {
				if !strings.Contains(lowerName, lt) {
					ok = false
					break
				}
			}
			if ok {
				hits = append(hits, makeHit(doc, 0, doc.Name, terms[0], 1))
			}
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Count != hits[j].Count {
			return hits[i].Count > hits[j].Count
		}
		if hits[i].Path != hits[j].Path {
			return hits[i].Path < hits[j].Path
		}
		return hits[i].Page < hits[j].Page
	})
	total := len(hits)
	if len(hits) > limit {
		hits = hits[:limit]
	}
	if hits == nil {
		hits = []SearchHit{}
	}
	return SearchResult{Hits: hits, Total: total,
		Message: fmt.Sprintf("命中 %d 处", total)}
}

func makeHit(doc *indexDoc, page int, text, term string, count int) SearchHit {
	runes := []rune(text)
	lower := []rune(strings.ToLower(text))
	termRunes := []rune(strings.ToLower(term))
	pos := runeIndex(lower, termRunes)
	if pos < 0 {
		pos = 0
	}
	const context = 40
	start := max(0, pos-context)
	end := min(len(runes), pos+len(termRunes)+context)
	snippet := strings.ReplaceAll(string(runes[start:end]), "\n", " ")
	prefix := ""
	if start > 0 {
		prefix = "…"
	}
	suffix := ""
	if end < len(runes) {
		suffix = "…"
	}
	uncertain := page > 0 && doc.PageMapVersion != currentPageMap
	if uncertain {
		page = 0
	}
	return SearchHit{
		Path: doc.Path, Name: doc.Name, Page: page, PageUnverified: uncertain,
		Snippet:     prefix + snippet + suffix,
		MatchStart:  utf8.RuneCountInString(prefix) + (pos - start),
		MatchLength: len(termRunes),
		Count:       count,
	}
}

func runeIndex(haystack, needle []rune) int {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return -1
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		match := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// ---- OFD text ----

func extractOfdText(data []byte) ([]string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("OFD 容器不可读：%w", err)
	}
	entries := map[string]*zip.File{}
	for _, f := range zr.File {
		if entries[f.Name] != nil {
			return nil, fmt.Errorf("OFD 存在重复条目：%s", f.Name)
		}
		entries[f.Name] = f
	}
	read := func(name string) ([]byte, error) {
		f := entries[name]
		if f == nil {
			return nil, fmt.Errorf("OFD 缺少 %s", name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		if f.UncompressedSize64 > 64<<20 {
			return nil, fmt.Errorf("OFD 页面或目录过大：%s", name)
		}
		return io.ReadAll(io.LimitReader(rc, (64<<20)+1))
	}
	docData, err := read("Doc_0/Document.xml")
	if err != nil {
		return nil, err
	}
	var doc struct {
		XMLName xml.Name `xml:"Document"`
		Pages   []struct {
			Loc string `xml:"BaseLoc,attr"`
		} `xml:"Pages>Page"`
	}
	if err := xml.Unmarshal(docData, &doc); err != nil {
		return nil, fmt.Errorf("OFD 页目录不完整：%w", err)
	}
	if len(doc.Pages) == 0 {
		return nil, errors.New("OFD 中没有页面")
	}
	pages := make([]string, 0, len(doc.Pages))
	for i, pg := range doc.Pages {
		if strings.TrimSpace(pg.Loc) == "" {
			return nil, fmt.Errorf("第 %d 页缺少 OFD 页面位置", i+1)
		}
		content, err := read("Doc_0/" + pg.Loc)
		if err != nil {
			return nil, fmt.Errorf("第 %d 页不可读：%w", i+1, err)
		}
		text, err := ofdPageText(content)
		if err != nil {
			return nil, fmt.Errorf("第 %d 页不可读：%w", i+1, err)
		}
		pages = append(pages, text)
	}
	return pages, nil
}

// ofdPageText joins each TextObject's TextCode runs into one line.
func ofdPageText(content []byte) (string, error) {
	depth := 0
	root := false
	dec := xml.NewDecoder(bytes.NewReader(content))
	var lines []string
	var line strings.Builder
	inTextObject, inTextCode := false, false
	flush := func() {
		if s := strings.TrimSpace(line.String()); s != "" {
			lines = append(lines, s)
		}
		line.Reset()
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				if root || t.Name.Local != "Page" {
					return "", errors.New("OFD 页面根节点不正确")
				}
				root = true
			}
			depth++
			switch t.Name.Local {
			case "TextObject":
				flush()
				inTextObject = true
			case "TextCode":
				inTextCode = inTextObject
			}
		case xml.EndElement:
			depth--
			switch t.Name.Local {
			case "TextObject":
				flush()
				inTextObject = false
			case "TextCode":
				inTextCode = false
			}
		case xml.CharData:
			if inTextCode {
				line.WriteString(string(t))
			}
		}
	}
	flush()
	if !root || depth != 0 {
		return "", errors.New("OFD 页面不完整")
	}
	return strings.Join(lines, "\n"), nil
}
