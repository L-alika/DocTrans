package core

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Inherited resources/boxes/rotation on both roots deliberately differ.
func scanDuplexFixture(side string, count, rot int) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	bodies := []string{"<< /Type /Catalog /Pages 2 0 R >>", "", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"}
	crop := "[3 5 177 115]"
	fontName := "Helvetica"
	if side == "BACK" {
		crop = "[12 8 168 108]"
		fontName = "Courier"
	}
	bodies[2] = fmt.Sprintf("<< /Type /Font /Subtype /Type1 /BaseFont /%s >>", fontName)
	kids := ""
	for p := 1; p <= count; p++ {
		n := 4 + (p-1)*2
		kids += fmt.Sprintf("%d 0 R ", n)
		drawing := fmt.Sprintf("0.2 0.5 0.8 rg %d 15 20 15 re f\n0 g BT /Inherited 13 Tf 17 70 Td (%s-%02d) Tj ET\n", 20+3*p, side, p)
		filter := ""
		if side == "BROKEN" {
			filter = " /Filter /FlateDecode"
		}
		bodies = append(bodies, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R >>", n+1), fmt.Sprintf("<< /Length %d%s >>\nstream\n%sendstream", len(drawing), filter, drawing))
	}
	bodies[1] = fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] /MediaBox [0 0 180 120] /CropBox %s /Rotate %d /Resources << /Font << /Inherited 3 0 R >> >> >>", count, kids, crop, rot)
	offsets := []int{0}
	for i, body := range bodies {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, off := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), x)
	return b.Bytes()
}
func duplexTestPair(t *testing.T, a, b []byte) (*Queue, []string, string) {
	t.Helper()
	root := t.TempDir()
	out := filepath.Join(root, "out")
	if e := os.Mkdir(out, 0700); e != nil {
		t.Fatal(e)
	}
	paths := []string{filepath.Join(root, "front.pdf"), filepath.Join(root, "back.pdf")}
	q := &Queue{}
	items := []File{}
	for i, data := range [][]byte{a, b} {
		if e := os.WriteFile(paths[i], data, 0600); e != nil {
			t.Fatal(e)
		}
		items = append(items, File{Path: paths[i], Kind: "PDF", Size: int64(len(data))})
	}
	q.jobs = []*Job{{state: State{ID: 1, Status: "done"}, files: items}}
	return q, paths, out
}
func TestDuplexNativeOrderAndProof(t *testing.T) {
	for _, case_ := range []struct {
		name          string
		front, back   int
		reverse, tail bool
	}{
		{"same", 3, 3, false, false}, {"reverse", 4, 4, true, false}, {"odd-tail", 5, 4, true, true},
	} {
		t.Run(case_.name, func(t *testing.T) {
			a := scanDuplexFixture("FRONT", case_.front, 0)
			b := scanDuplexFixture("BACK", case_.back, 90)
			q, paths, out := duplexTestPair(t, a, b)
			s := new(DuplexSessions)
			r, e := s.Inspect(q, 1)
			if e != nil {
				t.Fatal(e)
			}
			order := "same"
			if case_.reverse {
				order = "reverse"
			}
			result, e := s.Export(q, 1, r.Token, DuplexRequest{1, order, case_.tail, true}, out)
			if e != nil {
				t.Fatal(e)
			}
			if result.Pages != case_.front+case_.back {
				t.Fatal(result)
			}
			data, e := os.ReadFile(filepath.Join(result.Dir, "duplex.pdf"))
			if e != nil {
				t.Fatal(e)
			}
			c, e := duplexContext(data)
			if e != nil {
				t.Fatal(e)
			}
			proofs, e := duplexProofs(c)
			if e != nil {
				t.Fatal(e)
			}
			ac, _ := duplexContext(a)
			bc, _ := duplexContext(b)
			ap, _ := duplexProofs(ac)
			bp, _ := duplexProofs(bc)
			plan, _ := duplexOrder(case_.front, case_.back, order, case_.tail)
			all := append(ap, bp...)
			expected := []string{}
			for _, n := range plan {
				expected = append(expected, all[n-1])
			}
			if !slices.Equal(proofs, expected) {
				t.Fatal("page proof mismatch")
			}
			for n, path := range paths {
				v, e := os.ReadFile(path)
				if e != nil || !bytes.Equal(v, [][]byte{a, b}[n]) {
					t.Fatal("original changed", e)
				}
			}
		})
	}
}
func TestDuplexPreflightAndSessionGuard(t *testing.T) {
	a := scanDuplexFixture("FRONT", 3, 0)
	b := scanDuplexFixture("BACK", 2, 90)
	q, p, out := duplexTestPair(t, a, b)
	s := new(DuplexSessions)
	r, e := s.Inspect(q, 1)
	if e != nil {
		t.Fatal(e)
	}
	req := DuplexRequest{1, "reverse", true, true}
	for _, invalid := range []DuplexRequest{{1, "reverse", false, true}, {2, "same", false, true}, {1, "", true, true}, {1, "reverse", true, false}} {
		if _, e = s.Export(q, 1, r.Token, invalid, out); e == nil {
			t.Fatal("invalid mapping accepted", invalid)
		}
	}
	handler := s.AssetHandler(q, http.NotFoundHandler())
	get := func(method, path, key string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-Duplex-Token", key)
		handler.ServeHTTP(w, req)
		return w.Code
	}
	for _, path := range []string{"/duplex-preview/1/3", "/duplex-preview/1/../1", "/duplex-preview/2/1", "/duplex-preview/01/1", "/duplex-preview/1/1?x=1"} {
		if get("GET", path, r.Token) == 200 {
			t.Fatal(path)
		}
	}
	if get("GET", "/duplex-preview/1/1", "guess") == 200 || get("POST", "/duplex-preview/1/1", r.Token) == 200 {
		t.Fatal("unauthorized route")
	}
	if get("GET", "/duplex-preview/1/1", r.Token) != 200 {
		t.Fatal("valid preview failed")
	}
	newer, e := s.Inspect(q, 1)
	if e != nil || newer.Token == r.Token || get("GET", "/duplex-preview/1/1", r.Token) == 200 {
		t.Fatal("old session accepted")
	}
	s.Close(newer.Token)
	if get("GET", "/duplex-preview/1/1", newer.Token) == 200 {
		t.Fatal("closed session accepted")
	}
	r, e = s.Inspect(q, 1)
	if e != nil {
		t.Fatal(e)
	}
	s.mu.Lock()
	s.current.until = time.Now().Add(-time.Second)
	s.mu.Unlock()
	if get("GET", "/duplex-preview/1/1", r.Token) == 200 {
		t.Fatal("expired session")
	}
	r, e = s.Inspect(q, 1)
	if e != nil {
		t.Fatal(e)
	}
	// Replace with identical bytes at a new inode/file identity.
	replacement := p[0] + ".replacement"
	if e = os.WriteFile(replacement, a, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(p[0]); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(replacement, p[0]); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Export(q, 1, r.Token, req, out); e == nil {
		t.Fatal("same-byte replacement accepted")
	}
	if items, _ := os.ReadDir(out); len(items) != 0 {
		t.Fatal("unexpected product", items)
	}
	r, e = s.Inspect(q, 1)
	if e != nil {
		t.Fatal(e)
	}
	if e = q.Move(1, 0, 1); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Export(q, 1, r.Token, req, out); e == nil {
		t.Fatal("reordered batch accepted")
	}
}
func TestDuplexRejectProtectedOrBroken(t *testing.T) {
	a := scanDuplexFixture("FRONT", 2, 0)
	for _, b := range [][]byte{[]byte("%PDF-1.4 corrupt"), scanDuplexFixture("BROKEN", 2, 0), featurePDF("/AcroForm 4 0 R", "<< /Fields [5 0 R] /SigFlags 3 >>", "<< /FT /Sig /T (test) >>")} {
		q, _, out := duplexTestPair(t, a, b)
		s := new(DuplexSessions)
		if r, e := s.Inspect(q, 1); e == nil || r.Token != "" {
			t.Fatal("unsafe preflight", r, e)
		}
		if items, _ := os.ReadDir(out); len(items) != 0 {
			t.Fatal("unexpected product")
		}
	}
	for _, v := range [][2]int{{3, 1}, {1, 3}, {1, 2}, {501, 500}, {0, 1}} {
		if _, e := duplexOrder(v[0], v[1], "same", true); e == nil {
			t.Fatal(v)
		}
	}
	if _, e := duplexOrder(2, 2, "same", true); e == nil {
		t.Fatal("ambiguous tail")
	}
}
func TestDuplexProofDetectsVisibleResourceChange(t *testing.T) {
	src := scanDuplexFixture("FRONT", 2, 0)
	c, e := duplexContext(src)
	if e != nil {
		t.Fatal(e)
	}
	p, e := duplexProofs(c)
	if e != nil {
		t.Fatal(e)
	}
	// Change only a resource. Page-content operators remain identical.
	modified := []byte(strings.Replace(string(src), "/Helvetica", "/Courier  ", 1))
	d, e := duplexContext(modified)
	if e != nil {
		t.Fatal(e)
	}
	q, e := duplexProofs(d)
	if e != nil {
		t.Fatal(e)
	}
	if slices.Equal(p, q) {
		t.Fatal("resource substitution went undetected")
	}
}

func TestDuplexDirectAndEscapedEncryptionMarker(t *testing.T) {
	plain := scanDuplexFixture("FRONT", 2, 0)
	for _, value := range []string{"/Encrypt << /Filter /Standard >>", "/Encrypt 7 0 R", "/Encr#79pt <<>>", "/E#6ecrypt/Filter", "/Encrypt null"} {
		b := bytes.Replace(plain, []byte("trailer\n<<"), []byte("trailer\n<< "+value+" "), 1)
		if e := checkDuplexEncryption(b); e == nil || !strings.Contains(e.Error(), "加密") {
			t.Fatal("missed trailer protection", value, e)
		}
	}
	ordinary := scanDuplexFixture("/Encrypt", 2, 0)
	ordinary = bytes.Replace(ordinary, []byte("trailer\n<<"), []byte("trailer\n<< /Ordinary << /Encrypt /Example >> "), 1)
	if _, e := duplexContext(ordinary); e != nil {
		t.Fatal("ordinary visible text or nested dictionary incorrectly blocked", e)
	}
	// A xref stream differs from a classic xref table: its object dictionary
	// carries the trailer keys, while its arbitrary stream body does not.
	makeStream := func(key string) []byte {
		return []byte("%PDF-1.5\n1 0 obj\n<< /Type /XRef /Size 2 " + key + " /Length 1 >>\nstream\nX\nendstream\nendobj\nstartxref\n9\n%%EOF\n")
	}
	if e := checkDuplexEncryption(makeStream("/Encr#79pt <<>>")); e == nil || !strings.Contains(e.Error(), "加密") {
		t.Fatal("xref stream encryption ignored", e)
	}
	if e := checkDuplexEncryption(makeStream("/Other (/Encrypt)")); e != nil {
		t.Fatal("ordinary xref dictionary value flagged", e)
	}
}

func TestDuplexHistoricalTrailerProtection(t *testing.T) {
	old := scanDuplexFixture("FRONT", 2, 0)
	// An incremental trailer may refer back to an earlier protected trailer.
	x := bytes.LastIndex(old, []byte("startxref\n"))
	if x < 0 {
		t.Fatal("fixture")
	}
	prevText := strings.SplitN(string(old[x+10:]), "\n", 2)[0]
	prev, e := strconv.Atoi(prevText)
	if e != nil {
		t.Fatal(e)
	}
	old = bytes.Replace(old, []byte("trailer\n<<"), []byte("trailer\n<< /Encrypt << /Filter /Standard >> "), 1)
	off := len(old)
	newSection := fmt.Sprintf("xref\n0 1\n0000000000 65535 f \ntrailer\n<< /Size 8 /Root 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", prev, off)
	if e = checkDuplexEncryption(append(old, []byte(newSection)...)); e == nil || !strings.Contains(e.Error(), "加密") {
		t.Fatal("historical trailer ignored", e)
	}
	wrong := bytes.Replace([]byte(newSection), []byte(fmt.Sprintf("/Prev %d", prev)), []byte("/Prev 99999999"), 1)
	if e = checkDuplexEncryption(append(old, wrong...)); e == nil || !strings.Contains(e.Error(), "确认") {
		t.Fatal("ambiguous xref path accepted", e)
	}
}

func TestDuplexRepeatedSaveAndFailedDestination(t *testing.T) {
	a, b := scanDuplexFixture("FRONT", 2, 0), scanDuplexFixture("BACK", 2, 90)
	q, paths, out := duplexTestPair(t, a, b)
	s := new(DuplexSessions)
	r, e := s.Inspect(q, 1)
	if e != nil {
		t.Fatal(e)
	}
	request := DuplexRequest{1, "same", false, true}
	first, e := s.Export(q, 1, r.Token, request, out)
	if e != nil {
		t.Fatal(e)
	}
	old, e := os.ReadFile(filepath.Join(first.Dir, "duplex.pdf"))
	if e != nil {
		t.Fatal(e)
	}
	second, e := s.Export(q, 1, r.Token, request, out)
	if e != nil || first.Dir == second.Dir {
		t.Fatal("no new output folder", second, e)
	}
	if _, e = s.Export(q, 1, r.Token, request, paths[0]); e == nil {
		t.Fatal("invalid output parent accepted")
	}
	again, e := os.ReadFile(filepath.Join(first.Dir, "duplex.pdf"))
	if e != nil || !bytes.Equal(old, again) {
		t.Fatal("prior product overwritten")
	}
	for i, p := range paths {
		data, e := os.ReadFile(p)
		if e != nil || !bytes.Equal(data, [][]byte{a, b}[i]) {
			t.Fatal("source changed", e)
		}
	}
	for _, dir := range []string{first.Dir, second.Dir} {
		files, e := os.ReadDir(dir)
		if e != nil || len(files) != 1 || files[0].Name() != "duplex.pdf" {
			t.Fatal("unexpected temporary file", files, e)
		}
	}
}
