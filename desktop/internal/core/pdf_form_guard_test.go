package core

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func formGuardFixture(body string, forms []string, ring bool, broken int) []byte {
	// page 3, page stream 4, Forms from 5; each Form has its own or inherited
	// resource mapping, one reference per reachable edge. Use valid PDF xrefs.
	stream := func(dict, raw string) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(raw), raw)
	}
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "", stream("", body)}
	var resources strings.Builder
	for i := range forms {
		fmt.Fprintf(&resources, " /F%d %d 0 R", i, i+5)
	}
	objs[2] = "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R /Resources << /XObject <<" + resources.String() + " >> >> >>"
	for i, f := range forms {
		// Omit /Resources; inherited resource scope carries the same map. For
		// selected cases attach independent dictionary of the actual same refs.
		dict := "/Type /XObject /Subtype /Form /BBox [0 0 200 200]"
		if ring && i == 0 {
			dict += " /Resources << /XObject <<" + resources.String() + " >> >>"
		}
		if i == broken {
			dict += " /Filter /FlateDecode"
		}
		objs = append(objs, stream(dict, f))
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.5\n")
	offsets := []int{0}
	for i, o := range objs {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, n := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), x)
	return b.Bytes()
}
func formGuardContext(t *testing.T, b []byte) *model.Context {
	t.Helper()
	c := model.NewDefaultConfiguration()
	c.Offline = true
	ctx, e := api.ReadContext(bytes.NewReader(b), c)
	if e != nil {
		t.Fatal(e)
	}
	if e = ctx.EnsurePageCount(); e != nil {
		t.Fatal(e)
	}
	return ctx
}
func TestFormGuardInvokedNotUnusedAndStrictScope(t *testing.T) {
	forms := []string{"/F1 Do", "0 g 10 20 40 40 re f", "not compressed data"}
	// Bad Form F2 is listed, but not executed. The two legitimate levels F0/F1
	// remain usable; strings and comments mentioning F2 are not instructions.
	body := "q /F0 Do Q\n% /F2 Do\nBT (/F2 Do) Tj ET\n"
	for _, withLocal := range []bool{false, true} {
		ctx := formGuardContext(t, formGuardFixture(body, forms, withLocal, 2))
		if e := checkIndexPageContent(ctx, 1); e != nil {
			t.Fatal("unused bad resource blocked a valid page", withLocal, e)
		}
		if e := checkIndexPageContent(formGuardContext(t, formGuardFixture("/F#32 Do", forms, withLocal, 2)), 1); e == nil {
			t.Fatal("escaped actually invoked bad Form passed")
		}
	}
	cycle := formGuardContext(t, formGuardFixture("/F0 Do", []string{"/F1 Do", "/F0 Do"}, true, -1))
	if e := checkIndexPageContent(cycle, 1); e == nil || !strings.Contains(e.Error(), "循环") {
		t.Fatal("cycle unguarded", e)
	}
	long := make([]string, 35)
	for i := range long {
		if i+1 < len(long) {
			long[i] = fmt.Sprintf("/F%d Do", i+1)
		} else {
			long[i] = "0 g 0 0 1 1 re f"
		}
	}
	deep := formGuardContext(t, formGuardFixture("/F0 Do", long, false, -1))
	if e := checkIndexPageContent(deep, 1); e == nil || !strings.Contains(e.Error(), "32 层") {
		t.Fatal("depth unguarded", e)
	}
	ctx := formGuardContext(t, formGuardFixture("/F0 Do", []string{"0 g 10 20 40 40 re f"}, false, -1))
	budget := int64(len("/F0 Do") + len("0 g 10 20 40 40 re f") - 1)
	if e := checkPageContentBudget(ctx, 1, &budget); !errors.Is(e, contentLimit) {
		t.Fatal("aggregate budget unguarded", e)
	}
	// Unused data does not get charged; only top-level content and reachable
	// Forms count against the same physical-page budget.
	ctx = formGuardContext(t, formGuardFixture("0 g 1 1 2 2 re f", []string{strings.Repeat("q Q ", 10000)}, false, -1))
	budget = int64(len("0 g 1 1 2 2 re f"))
	if e := checkPageContentBudget(ctx, 1, &budget); e != nil || budget != 0 {
		t.Fatal("unused stream consumed budget", e, budget)
	}
}
func TestFormGuardLexicalOperandsAndInlineImage(t *testing.T) {
	// Arbitrary unfiltered image bytes contain the six printable bytes "/Fm Do".
	// Only the real visible graphics operator after EI may be followed.
	input := "BT (nested ( /Ignored Do ) \\) text) Tj ET\n[/Fake ( /Ignored Do )] TJ\n/Span << /ActualText (Do /Ignored) >> BDC EMC\n% /Ignored Do\nBI /W 6 /H 1 /BPC 8 /CS /G ID\n/Fm Do\nEI\n/F#30 Do\n"
	var actual []string
	if e := invokedXObjects([]byte(input), func(n string) error { actual = append(actual, n); return nil }); e != nil || len(actual) != 1 || actual[0] != "F0" {
		t.Fatal(actual, e)
	}
	for _, bad := range []string{"BI /W 6 /H 1 /BPC 8 /CS /G ID\n/Fm Do", "BI /W 1 /H 1 /BPC 8 /CS /G /F /DCT ID x EI /F0 Do", "/F0 (bad) Do", "[ (/fake Do)"} {
		if e := invokedXObjects([]byte(bad), func(string) error { return nil }); e == nil {
			t.Fatal("ambiguous or malformed instructions accepted", bad)
		}
	}
}
