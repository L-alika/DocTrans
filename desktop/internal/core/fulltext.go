package core

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// Full-text search (stage 9) over the text layer of double-layer PDF
// and OFD products, with a local JSON index in the user data directory
// (fulltext-index.json) instead of a heavyweight engine like the old
// Lucene setup. The index stores per-page text; search is a substring
// scan, which is exact for Chinese keywords and fast enough for a
// desktop archive (thousands of pages scan in milliseconds). Updates
// are incremental: unchanged files (path+size+mtime) are skipped,
// changed files re-extracted, and entries whose file disappeared are
// pruned.
//
// PDF extraction reads ToUnicode CMaps and decodes Tj/TJ show-text
// operators in content streams — that covers DocTrans double-layer
// PDFs and typical LibreOffice PDFs. It is not a general PDF text
// extractor: PDFs with compressed object streams, encryption, or
// fonts without ToUnicode may yield no text, which is reported per
// file instead of silently indexing nothing. OFD extraction reads
// TextObject/TextCode in page order.

type indexDoc struct {
	Path        string
	Name        string
	Size        int64
	ModUnixNano int64
	Pages       []string
	IndexedAt   string
}

type FulltextIndex struct {
	dir string
	mu  sync.Mutex
	// docs keyed by lower-cased absolute path (Windows paths are
	// case-insensitive; the stored Path keeps the original case).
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
			ix.docs[strings.ToLower(d.Path)] = d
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
	Docs  int
	Pages int
	Chars int
}

func (ix *FulltextIndex) Stats() FulltextStats {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	var s FulltextStats
	s.Docs = len(ix.docs)
	for _, d := range ix.docs {
		s.Pages += len(d.Pages)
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

// extractTextPages returns per-page text for one PDF/OFD file.
func extractTextPages(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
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

func (ix *FulltextIndex) indexFiles(paths []string, step func(string), force bool) IndexResult {
	var res IndexResult
	ix.mu.Lock()
	defer ix.mu.Unlock()
	for i, path := range paths {
		if step != nil {
			step(fmt.Sprintf("建索引 %d / %d：%s", i+1, len(paths), filepath.Base(path)))
		}
		if !indexableExt(path) {
			res.Skipped++
			continue
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			abs = filepath.Clean(path)
		}
		info, err := os.Stat(abs)
		if err != nil || info.IsDir() {
			res.Failed++
			res.Errors = appendCapped(res.Errors,
				fmt.Sprintf("%s：无法读取", filepath.Base(path)))
			continue
		}
		key := strings.ToLower(abs)
		if old := ix.docs[key]; old != nil &&
			old.Size == info.Size() && old.ModUnixNano == info.ModTime().UnixNano() {
			res.Skipped++
			continue
		}
		pages, err := extractTextPages(abs)
		if err != nil {
			res.Failed++
			res.Errors = appendCapped(res.Errors,
				fmt.Sprintf("%s：%s", filepath.Base(path), err))
			continue
		}
		total := 0
		for j, p := range pages {
			if r := []rune(p); len(r) > maxPageRunes {
				pages[j] = string(r[:maxPageRunes])
			}
			total += utf8.RuneCountInString(strings.TrimSpace(pages[j]))
		}
		if total == 0 {
			// Single-layer product or a PDF we cannot read text from:
			// say so, and do not keep a stale entry for it.
			delete(ix.docs, key)
			res.Failed++
			res.Errors = appendCapped(res.Errors,
				fmt.Sprintf("%s：没有可索引的文字层（单层文件或文字层无法解析）",
					filepath.Base(path)))
			continue
		}
		ix.docs[key] = &indexDoc{
			Path: abs, Name: filepath.Base(abs), Size: info.Size(),
			ModUnixNano: info.ModTime().UnixNano(), Pages: pages,
			IndexedAt: ix.now(),
		}
		res.Indexed++
	}
	if res.Indexed > 0 {
		ix.dirty += res.Indexed
	}
	if ix.dirty > 0 && (force || ix.dirty >= 20 ||
		time.Since(ix.lastPersist) >= 5*time.Second) {
		if err := ix.persistLocked(); err != nil {
			res.Failed++
			res.Errors = appendCapped(res.Errors, "索引保存失败："+err.Error())
		}
	}
	res.Message = fmt.Sprintf("新索引 %d 个，跳过 %d 个，失败 %d 个", res.Indexed, res.Skipped, res.Failed)
	return res
}

func appendCapped(list []string, s string) []string {
	if len(list) < 10 {
		return append(list, s)
	}
	return list
}

// IndexDir recursively indexes PDF/OFD under root and removes index
// entries under root whose file no longer exists.
func (ix *FulltextIndex) IndexDir(root string, step func(string)) (IndexResult, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = filepath.Clean(root)
	}
	var paths []string
	seen := map[string]bool{}
	err = filepath.WalkDir(abs, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if !d.IsDir() && d.Type().IsRegular() && indexableExt(path) {
			paths = append(paths, path)
			seen[strings.ToLower(path)] = true
		}
		return nil
	})
	if err != nil {
		return IndexResult{}, err
	}
	res := ix.IndexFiles(paths, step)
	// Prune stale entries under this root.
	ix.mu.Lock()
	prefix := strings.ToLower(abs) + string(filepath.Separator)
	for key, doc := range ix.docs {
		if strings.HasPrefix(key, prefix) && !seen[key] {
			delete(ix.docs, key)
			_ = doc
			res.Removed++
		}
	}
	if res.Removed > 0 {
		ix.persistLocked()
	}
	ix.mu.Unlock()
	if res.Removed > 0 {
		res.Message += fmt.Sprintf("，清理失效 %d 个", res.Removed)
	}
	return res, nil
}

// Prune removes entries whose file no longer exists.
func (ix *FulltextIndex) Prune() (int, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	removed := 0
	for key, doc := range ix.docs {
		if _, err := os.Stat(doc.Path); err != nil {
			delete(ix.docs, key)
			removed++
		}
	}
	if removed > 0 {
		if err := ix.persistLocked(); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func (ix *FulltextIndex) Clear() error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	ix.docs = map[string]*indexDoc{}
	return ix.persistLocked()
}

type SearchHit struct {
	Path        string
	Name        string
	Page        int // 1-based; 0 = filename match
	Snippet     string
	MatchStart  int // rune offset of the match inside Snippet
	MatchLength int // rune length of the match
	Count       int // occurrences on this page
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
	return SearchHit{
		Path: doc.Path, Name: doc.Name, Page: page,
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
		return io.ReadAll(io.LimitReader(rc, 64<<20))
	}
	docData, err := read("Doc_0/Document.xml")
	if err != nil {
		return nil, err
	}
	pageLocs := xmlAttrs(docData, "Page", "BaseLoc")
	if len(pageLocs) == 0 {
		return nil, errors.New("OFD 中没有页面")
	}
	pages := make([]string, 0, len(pageLocs))
	for _, loc := range pageLocs {
		content, err := read("Doc_0/" + loc)
		if err != nil {
			return nil, err
		}
		pages = append(pages, ofdPageText(content))
	}
	return pages, nil
}

// ofdPageText joins each TextObject's TextCode runs into one line.
func ofdPageText(content []byte) string {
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
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "TextObject":
				flush()
				inTextObject = true
			case "TextCode":
				inTextCode = inTextObject
			}
		case xml.EndElement:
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
	return strings.Join(lines, "\n")
}

// ---- PDF text ----

var (
	pdfObjRe         = regexp.MustCompile(`(?m)^(\d+)\s+\d+\s+obj\b`)
	pdfKidsRe        = regexp.MustCompile(`/Kids\s*\[([^\]]*)\]`)
	pdfRefRe         = regexp.MustCompile(`(\d+)\s+\d+\s+R`)
	pdfContentsRe    = regexp.MustCompile(`/Contents\s+(\d+)\s+\d+\s+R`)
	pdfContentsArrRe = regexp.MustCompile(`/Contents\s*\[([^\]]*)\]`)
	pdfTypePageRe    = regexp.MustCompile(`/Type\s*/Page([^a-zA-Z]|$)`)
	bfCharRe         = regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
	bfRangeRe        = regexp.MustCompile(`<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>\s*<([0-9A-Fa-f]+)>`)
	hexShowRe        = regexp.MustCompile(`<([0-9A-Fa-f\s]+)>\s*(?:Tj|'|")`)
	tjArrayRe        = regexp.MustCompile(`\[((?:[^\[\]]|\([^)]*\))*)\]\s*TJ`)
	hexInArrayRe     = regexp.MustCompile(`<([0-9A-Fa-f\s]+)>`)
	literalShowRe    = regexp.MustCompile(`\((?:\\.|[^\\()])*\)\s*(?:Tj|'|")`)
)

// extractPdfText decodes the text layer page by page. Page order
// follows the /Kids array when present; content streams are the ones
// each page references. Without that structure it falls back to every
// stream that shows text, in object order.
func extractPdfText(data []byte) ([]string, error) {
	if !bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF-")) {
		return nil, errors.New("不是有效的 PDF")
	}
	if bytes.Contains(data, []byte("/Encrypt")) {
		return nil, errors.New("PDF 已加密，无法索引文字层")
	}
	objects := pdfObjects(data)
	cmap := map[uint32]string{}
	for _, body := range objects {
		if stream, ok := pdfStream(body); ok {
			parseToUnicode(stream, cmap)
		}
	}
	// Page object numbers in document order, expanding nested
	// page-tree nodes. Roots are Kids-bearing objects that are not
	// themselves referenced as a kid.
	kidsOf := map[int][]int{}
	referenced := map[int]bool{}
	for num, body := range objects {
		if m := pdfKidsRe.FindSubmatch(body); m != nil {
			for _, ref := range pdfRefRe.FindAllSubmatch(m[1], -1) {
				n, _ := strconv.Atoi(string(ref[1]))
				kidsOf[num] = append(kidsOf[num], n)
				referenced[n] = true
			}
		}
	}
	var pageObjs []int
	var expand func(num int, depth int)
	expand = func(num int, depth int) {
		if depth > 32 {
			return
		}
		if pdfTypePageRe.Match(objects[num]) {
			pageObjs = append(pageObjs, num)
			return
		}
		for _, kid := range kidsOf[num] {
			expand(kid, depth+1)
		}
	}
	var roots []int
	for num := range kidsOf {
		if !referenced[num] {
			roots = append(roots, num)
		}
	}
	sort.Ints(roots)
	for _, root := range roots {
		expand(root, 0)
	}
	var pages []string
	if len(pageObjs) > 0 {
		for _, num := range pageObjs {
			body := objects[num]
			var contentRefs []int
			if m := pdfContentsArrRe.FindSubmatch(body); m != nil {
				for _, ref := range pdfRefRe.FindAllSubmatch(m[1], -1) {
					n, _ := strconv.Atoi(string(ref[1]))
					contentRefs = append(contentRefs, n)
				}
			} else if m := pdfContentsRe.FindSubmatch(body); m != nil {
				n, _ := strconv.Atoi(string(m[1]))
				contentRefs = append(contentRefs, n)
			}
			var text strings.Builder
			for _, ref := range contentRefs {
				if stream, ok := pdfStream(objects[ref]); ok {
					text.WriteString(decodeContentText(stream, cmap))
				}
			}
			pages = append(pages, strings.TrimSpace(text.String()))
		}
		return pages, nil
	}
	// Fallback: text-showing streams in object order.
	nums := make([]int, 0, len(objects))
	for num := range objects {
		nums = append(nums, num)
	}
	sort.Ints(nums)
	for _, num := range nums {
		stream, ok := pdfStream(objects[num])
		if !ok {
			continue
		}
		if text := strings.TrimSpace(decodeContentText(stream, cmap)); text != "" {
			pages = append(pages, text)
		}
	}
	if len(pages) == 0 {
		return nil, errors.New("PDF 没有可解析的文字层")
	}
	return pages, nil
}

// pdfObjects splits a classic-xref PDF into object bodies by number.
// Object streams (compressed xref) are not unpacked.
func pdfObjects(data []byte) map[int][]byte {
	objects := map[int][]byte{}
	locs := pdfObjRe.FindAllSubmatchIndex(data, -1)
	for i, loc := range locs {
		num, _ := strconv.Atoi(string(data[loc[2]:loc[3]]))
		end := len(data)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		body := data[loc[1]:end]
		if idx := bytes.Index(body, []byte("endobj")); idx >= 0 {
			body = body[:idx]
		}
		objects[num] = body
	}
	return objects
}

// pdfStream returns the decoded stream of an object body, if any.
func pdfStream(body []byte) ([]byte, bool) {
	start := bytes.Index(body, []byte("stream"))
	if start < 0 {
		return nil, false
	}
	rest := body[start+len("stream"):]
	if len(rest) > 0 && rest[0] == '\r' {
		rest = rest[1:]
	}
	if len(rest) > 0 && rest[0] == '\n' {
		rest = rest[1:]
	}
	end := bytes.LastIndex(rest, []byte("endstream"))
	if end < 0 {
		return nil, false
	}
	raw := bytes.TrimRight(rest[:end], "\r\n")
	if bytes.Contains(body[:start], []byte("FlateDecode")) {
		r, err := zlib.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, false
		}
		defer r.Close()
		decoded, err := io.ReadAll(io.LimitReader(r, 64<<20))
		if err != nil {
			return nil, false
		}
		return decoded, true
	}
	return raw, true
}

// parseToUnicode merges bfchar/bfrange mappings from a CMap stream.
// Merging across fonts can collide in foreign PDFs with several subset
// fonts; DocTrans products use one font, and the collision risk is
// documented rather than silently producing wrong text elsewhere.
func parseToUnicode(stream []byte, cmap map[uint32]string) {
	if !bytes.Contains(stream, []byte("beginbf")) {
		return
	}
	// bfrange first (three hex groups), then bfchar (two). Ranges with
	// an array destination are skipped.
	for _, m := range bfRangeRe.FindAllSubmatch(stream, -1) {
		lo, err1 := strconv.ParseUint(string(m[1]), 16, 32)
		hi, err2 := strconv.ParseUint(string(m[2]), 16, 32)
		dst, err3 := strconv.ParseUint(string(m[3]), 16, 32)
		if err1 != nil || err2 != nil || err3 != nil || hi < lo || hi-lo > 65536 {
			continue
		}
		for code := lo; code <= hi; code++ {
			cmap[uint32(code)] = string(rune(dst + (code - lo)))
		}
	}
	// bfchar sections only, so range lines are not double-read.
	for _, section := range strings.Split(string(stream), "beginbfchar") {
		end := strings.Index(section, "endbfchar")
		if end < 0 {
			continue
		}
		for _, m := range bfCharRe.FindAllStringSubmatch(section[:end], -1) {
			code, err := strconv.ParseUint(m[1], 16, 32)
			if err != nil {
				continue
			}
			cmap[uint32(code)] = decodeUTF16Hex(m[2])
		}
	}
}

func decodeUTF16Hex(hex string) string {
	if len(hex)%4 != 0 {
		// Single code unit written with fewer digits.
		if v, err := strconv.ParseUint(hex, 16, 32); err == nil {
			return string(rune(v))
		}
		return ""
	}
	units := make([]uint16, 0, len(hex)/4)
	for i := 0; i < len(hex); i += 4 {
		v, err := strconv.ParseUint(hex[i:i+4], 16, 16)
		if err != nil {
			return ""
		}
		units = append(units, uint16(v))
	}
	return string(utf16.Decode(units))
}

// decodeContentText extracts shown text (Tj / TJ / ' / ") from a
// content stream, one line per show operator. Hex strings decode as
// 2-byte codes through the ToUnicode map (1-byte when the map is
// empty and codes are ASCII); literal strings decode as UTF-16BE
// with BOM or as raw bytes.
func decodeContentText(content []byte, cmap map[uint32]string) string {
	type show struct {
		start, end int
		decoded    string
	}
	var shows []show
	text := string(content)
	for _, loc := range hexShowRe.FindAllStringSubmatchIndex(text, -1) {
		shows = append(shows, show{loc[0], loc[1],
			decodeHexCodes(text[loc[2]:loc[3]], cmap)})
	}
	for _, loc := range tjArrayRe.FindAllStringSubmatchIndex(text, -1) {
		var sb strings.Builder
		for _, hex := range hexInArrayRe.FindAllStringSubmatch(text[loc[2]:loc[3]], -1) {
			sb.WriteString(decodeHexCodes(hex[1], cmap))
		}
		for _, lit := range literalInArray(text[loc[2]:loc[3]]) {
			sb.WriteString(lit)
		}
		shows = append(shows, show{loc[0], loc[1], sb.String()})
	}
	for _, loc := range literalShowRe.FindAllStringIndex(text, -1) {
		raw := text[loc[0]:loc[1]]
		open := strings.Index(raw, "(")
		closeIdx := strings.LastIndex(raw, ")")
		if open >= 0 && closeIdx > open {
			shows = append(shows, show{loc[0], loc[1],
				decodeLiteral(raw[open+1 : closeIdx])})
		}
	}
	sort.Slice(shows, func(i, j int) bool { return shows[i].start < shows[j].start })
	var lines []string
	end := -1
	for _, sh := range shows {
		if sh.start < end {
			continue // inside a TJ array already counted
		}
		end = sh.end
		if s := strings.TrimSpace(sh.decoded); s != "" {
			lines = append(lines, s)
		}
	}
	return strings.Join(lines, "\n")
}

func literalInArray(array string) []string {
	var out []string
	re := regexp.MustCompile(`\((?:\\.|[^\\()])*\)`)
	// Only used when the array holds literal strings instead of hex;
	// hex arrays are handled by the caller and must not double-count.
	if strings.Contains(array, "<") {
		return nil
	}
	for _, m := range re.FindAllString(array, -1) {
		out = append(out, decodeLiteral(m[1:len(m)-1]))
	}
	return out
}

func decodeHexCodes(hex string, cmap map[uint32]string) string {
	hex = strings.Join(strings.Fields(hex), "")
	if len(hex)%2 == 1 {
		hex += "0"
	}
	raw := make([]byte, 0, len(hex)/2)
	for i := 0; i+2 <= len(hex); i += 2 {
		v, err := strconv.ParseUint(hex[i:i+2], 16, 8)
		if err != nil {
			return ""
		}
		raw = append(raw, byte(v))
	}
	if len(cmap) > 0 && len(raw)%2 == 0 {
		var sb strings.Builder
		for i := 0; i+2 <= len(raw); i += 2 {
			code := uint32(raw[i])<<8 | uint32(raw[i+1])
			if s, ok := cmap[code]; ok {
				sb.WriteString(s)
			} else if code < 128 && code >= 32 {
				sb.WriteByte(byte(code))
			}
		}
		return sb.String()
	}
	// No map: keep printable ASCII, drop the rest.
	var sb strings.Builder
	for _, b := range raw {
		if b >= 32 && b < 127 {
			sb.WriteByte(b)
		}
	}
	return sb.String()
}

func decodeLiteral(s string) string {
	var raw []byte
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 'n':
				raw = append(raw, '\n')
			case 'r':
				raw = append(raw, '\r')
			case 't':
				raw = append(raw, '\t')
			case '(', ')', '\\':
				raw = append(raw, s[i])
			default:
				if s[i] >= '0' && s[i] <= '7' {
					v := int(s[i] - '0')
					for k := 0; k < 2 && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '7'; k++ {
						i++
						v = v*8 + int(s[i]-'0')
					}
					raw = append(raw, byte(v))
				} else {
					raw = append(raw, s[i])
				}
			}
			continue
		}
		raw = append(raw, s[i])
	}
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		units := make([]uint16, 0, (len(raw)-2)/2)
		for i := 2; i+2 <= len(raw); i += 2 {
			units = append(units, uint16(raw[i])<<8|uint16(raw[i+1]))
		}
		return string(utf16.Decode(units))
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	// Latin-1 fallback.
	runes := make([]rune, len(raw))
	for i, b := range raw {
		runes[i] = rune(b)
	}
	return string(runes)
}
