package core

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A three-frame, uncompressed TIFF independent of the production decoder.
// Frames vary in size and color, so losing or reordering one is observable.
func threePageOFDInput() []byte {
	const ifdSize = 2 + 9*12 + 4
	var b bytes.Buffer
	b.Write([]byte{'I', 'I', 42, 0, 8, 0, 0, 0})
	u16 := func(v uint16) { _ = binary.Write(&b, binary.LittleEndian, v) }
	u32 := func(v uint32) { _ = binary.Write(&b, binary.LittleEndian, v) }
	pixel := uint32(8 + 3*ifdSize)
	for i := 0; i < 3; i++ {
		w := uint32(20 + i*4)
		h := uint32(10 + i*2)
		u16(9)
		for _, v := range [][3]uint32{{256, 4, w}, {257, 4, h}, {258, 3, 8}, {259, 3, 1}, {262, 3, 1}, {273, 4, pixel}, {277, 3, 1}, {278, 4, h}, {279, 4, w * h}} {
			u16(uint16(v[0]))
			u16(uint16(v[1]))
			u32(1)
			u32(v[2])
		}
		if i < 2 {
			u32(uint32(8 + (i+1)*ifdSize))
		} else {
			u32(0)
		}
		pixel += w * h
	}
	for i := 0; i < 3; i++ {
		b.Write(bytes.Repeat([]byte{byte(35 + 80*i)}, (20+i*4)*(10+i*2)))
	}
	return b.Bytes()
}

// Independent readback; deliberately does not call validateOFD or use its ID
// helpers. Count IDs across every XML member, resolve references by element
// type and inspect the public format declaration and CommonData order.
func assertOFDGeneratedIDs(t *testing.T, data []byte, pages, texts int) {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	ids := map[uint64]string{}
	type ref struct {
		id          uint64
		kind, where string
	}
	var refs []ref
	var common []string
	var max, actual uint64
	var pageCount, textCount, imageCount, layerCount, blockCount int
	parse := func(value string) uint64 {
		t.Helper()
		id, err := strconv.ParseUint(value, 10, 32)
		if err != nil || id == 0 {
			t.Fatalf("invalid ID %q", value)
		}
		return id
	}
	for _, f := range z.File {
		if !strings.HasSuffix(f.Name, ".xml") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		dec := xml.NewDecoder(rc)
		var stack []string
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			switch e := tok.(type) {
			case xml.StartElement:
				if len(stack) > 0 && stack[len(stack)-1] == "CommonData" {
					common = append(common, e.Name.Local)
				}
				stack = append(stack, e.Name.Local)
				attrs := map[string]string{}
				for _, a := range e.Attr {
					attrs[a.Name.Local] = a.Value
				}
				if value, ok := attrs["ID"]; ok {
					id := parse(value)
					if other := ids[id]; other != "" {
						t.Errorf("duplicate ID %d: %s and %s (%s)", id, other, e.Name.Local, f.Name)
					}
					ids[id] = e.Name.Local
					if id > actual {
						actual = id
					}
				}
				if f.Name == "OFD.xml" && e.Name.Local == "OFD" && (attrs["Version"] != "1.0" || attrs["DocType"] != "OFD" || e.Name.Space != "http://www.ofdspec.org/2016") {
					t.Errorf("incorrect OFD declaration: %+v", e)
				}
				switch e.Name.Local {
				case "Page":
					if attrs["BaseLoc"] != "" {
						pageCount++
						parse(attrs["ID"])
					}
				case "ImageObject":
					imageCount++
					parse(attrs["ID"])
					refs = append(refs, ref{parse(attrs["ResourceID"]), "MultiMedia", f.Name})
				case "TextObject":
					textCount++
					parse(attrs["ID"])
					refs = append(refs, ref{parse(attrs["Font"]), "Font", f.Name})
				case "Layer":
					layerCount++
					parse(attrs["ID"])
				case "PageBlock":
					blockCount++
					parse(attrs["ID"])
				}
				if value, ok := attrs["DrawParam"]; ok {
					refs = append(refs, ref{parse(value), "DrawParam", f.Name})
				}
			case xml.CharData:
				if len(stack) > 0 && stack[len(stack)-1] == "MaxUnitID" {
					max = parse(strings.TrimSpace(string(e)))
				}
			case xml.EndElement:
				stack = stack[:len(stack)-1]
			}
		}
		if err := rc.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if max == 0 || max != actual {
		t.Errorf("MaxUnitID=%d, actual=%d", max, actual)
	}
	if strings.Join(common, ",") != "MaxUnitID,PageArea,PublicRes,DocumentRes" {
		t.Errorf("incorrect CommonData order: %v", common)
	}
	for _, r := range refs {
		if ids[r.id] != r.kind {
			t.Errorf("reference %d -> %q, expected %s (%s)", r.id, ids[r.id], r.kind, r.where)
		}
	}
	if pageCount != pages || imageCount != pages || layerCount != pages || blockCount != pages || textCount != texts {
		t.Errorf("counts page=%d image=%d layer=%d block=%d text=%d; want %d pages %d text", pageCount, imageCount, layerCount, blockCount, textCount, pages, texts)
	}
}

func TestOFDManualTaskPreservesThreePageIdentity(t *testing.T) {
	input := threePageOFDInput()
	src := fixtureFile(t, t.TempDir(), "合成三页.tiff", input)
	center, err := NewTaskCenter(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer center.Close()
	spec := BatchSpec{Op: "ofd", Ofd: OfdOptions{Mode: "single", DPI: 300}}
	task, err := center.Create("", spec, []File{src}, t.TempDir(), false, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if err = center.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	got := waitTask(t, center, task.ID, "done", "failed")
	if got.Status != "done" || got.Done != 1 {
		t.Fatalf("conversion: %+v", got)
	}
	data, err := os.ReadFile(got.Items[0].OutputPath)
	if err != nil {
		t.Fatal(err)
	}
	assertOFDGeneratedIDs(t, data, 3, 0)
	for i := 0; i < 3; i++ {
		img, _, err := image.Decode(strings.NewReader(unzipText(t, data, fmt.Sprintf("Doc_0/Res/page_%d.jpg", i))))
		if err != nil || img.Bounds().Dx() != 20+i*4 || img.Bounds().Dy() != 10+i*2 {
			t.Fatalf("page %d: %v", i, err)
		}
		r, _, _, _ := img.At(0, 0).RGBA()
		if delta := int(r/257) - 35 - 80*i; delta < -3 || delta > 3 {
			t.Fatalf("page %d altered: %d", i, r/257)
		}
	}
	after, err := os.ReadFile(src.Path)
	if err != nil || !bytes.Equal(after, input) {
		t.Fatal("original changed", err)
	}
	t.Logf("three pages, source SHA256=%x, OFD SHA256=%x", sha256.Sum256(input), sha256.Sum256(data))
	exportStage12Vector(t, "three-page-task-input.tiff", input)
	exportStage12Vector(t, "three-page-task.ofd", data)
}

func TestOFDMultiPageDoubleLayerReferences(t *testing.T) {
	input := threePageOFDInput()
	src := fixtureFile(t, t.TempDir(), "searchable.tiff", input)
	// Horizontal line and vertical two-character line, exercising both text
	// allocation paths on each of the three real raster pages.
	engine := &fakeEngine{items: []OcrItem{
		{Text: "甲乙", Box: [][2]float64{{1, 1}, {10, 1}, {10, 3}, {1, 3}}},
		{Text: "丙丁", Box: [][2]float64{{1, 1}, {3, 1}, {3, 8}, {1, 8}}},
	}}
	res, err := RunOfd([]File{src}, OfdOptions{Mode: "double", DPI: 300}, t.TempDir(), engine, func(string) {}, nil)
	if err != nil || res.Pages != 3 || res.Done != 1 {
		t.Fatal(res, err)
	}
	data, err := os.ReadFile(filepath.Join(res.Dir, "searchable.ofd"))
	if err != nil {
		t.Fatal(err)
	}
	assertOFDGeneratedIDs(t, data, 3, 9)
	for i := 0; i < 3; i++ {
		content := unzipText(t, data, fmt.Sprintf("Doc_0/Pages/Page_%d/Content.xml", i))
		for _, s := range []string{">甲乙</ofd:TextCode>", ">丙</ofd:TextCode>", ">丁</ofd:TextCode>"} {
			if !strings.Contains(content, s) {
				t.Fatalf("page %d text missing: %s", i, s)
			}
		}
	}
	if !strings.Contains(unzipText(t, data, "Doc_0/DocumentRes.xml"), `Alpha="0"`) {
		t.Fatal("transparent text resource missing")
	}
	after, err := os.ReadFile(src.Path)
	if err != nil || !bytes.Equal(after, input) {
		t.Fatal("original changed", err)
	}
	exportStage12Vector(t, "three-page-double-layer.ofd", data)
}

func mutateOFDMember(t *testing.T, data []byte, part string, mutate func(string) string) []byte {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	changed := false
	for _, f := range z.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if f.Name == part {
			m := mutate(string(raw))
			if m == string(raw) {
				t.Fatal("mutation made no change", part)
			}
			raw = []byte(m)
			changed = true
		}
		entry, err := w.Create(f.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = entry.Write(raw); err != nil {
			t.Fatal(err)
		}
	}
	if !changed {
		t.Fatal("missing mutation part", part)
	}
	if err = w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestValidateOFDRejectsIdentityAndProfileDefects(t *testing.T) {
	pg := ofdPage{imgData: []byte{0xff, 0xd8}, imgFormat: "JPEG", imgW: 100, imgH: 100, pageWmm: 10, pageHmm: 10, items: []OcrItem{{Text: "A", Box: [][2]float64{{1, 1}, {10, 1}, {10, 5}, {1, 5}}}}}
	data, err := buildOFD([]ofdPage{pg})
	if err != nil {
		t.Fatal(err)
	}
	if err = validateOFD(data, 1); err != nil {
		t.Fatal("valid original", err)
	}
	const doc = "Doc_0/Document.xml"
	const pub = "Doc_0/PublicRes.xml"
	const res = "Doc_0/DocumentRes.xml"
	const page = "Doc_0/Pages/Page_0/Content.xml"
	font := xmlAttrs([]byte(unzipText(t, data, pub)), "Font", "ID")[0]
	draw := xmlAttrs([]byte(unzipText(t, data, res)), "DrawParam", "ID")[0]
	media := xmlAttrs([]byte(unzipText(t, data, res)), "MultiMedia", "ID")[0]
	max := xmlElemTexts([]byte(unzipText(t, data, doc)), "MaxUnitID")[0]
	pid := xmlAttrs([]byte(unzipText(t, data, doc)), "Page", "ID")[0]
	attr := func(name, value string) string { return fmt.Sprintf(`%s="%s"`, name, value) }
	change := func(old, new string) func(string) string {
		return func(s string) string { return strings.Replace(s, old, new, 1) }
	}
	maxNode := "<ofd:MaxUnitID>" + max + "</ofd:MaxUnitID>"
	maxValue, _ := strconv.Atoi(max)
	tests := []struct {
		name, part string
		fn         func(string) string
	}{
		{"page-font-collision", doc, change(attr("ID", pid), attr("ID", font))},
		{"numeric-alias-collision", doc, change(attr("ID", pid), attr("ID", "0"+font))},
		{"zero-id", pub, change(attr("ID", font), attr("ID", "0"))},
		{"negative-id", pub, change(attr("ID", font), attr("ID", "-1"))},
		{"overflow-id", pub, change(attr("ID", font), attr("ID", "4294967296"))},
		{"missing-id", pub, change(" "+attr("ID", font), "")},
		{"max-too-low", doc, change(maxNode, "<ofd:MaxUnitID>"+strconv.Itoa(maxValue-1)+"</ofd:MaxUnitID>")},
		{"max-too-high", doc, change(maxNode, "<ofd:MaxUnitID>"+strconv.Itoa(maxValue+1)+"</ofd:MaxUnitID>")},
		{"max-reordered", doc, func(s string) string {
			return strings.Replace(strings.Replace(s, maxNode, "", 1), "<ofd:PublicRes>", maxNode+"<ofd:PublicRes>", 1)
		}},
		{"unresolved-media", page, change(attr("ResourceID", media), attr("ResourceID", "9999"))},
		{"wrong-kind-media", page, change(attr("ResourceID", media), attr("ResourceID", font))},
		{"missing-media", page, change(" "+attr("ResourceID", media), "")},
		{"wrong-kind-font", page, change(attr("Font", font), attr("Font", draw))},
		{"missing-font", page, change(" "+attr("Font", font), "")},
		{"dangling-draw", page, change(attr("DrawParam", draw), attr("DrawParam", "9999"))},
		{"missing-draw", page, change(" "+attr("DrawParam", draw), "")},
		{"missing-media-file", res, change("<ofd:MediaFile>page_0.jpg</ofd:MediaFile>", "")},
		{"missing-page-location", doc, change(` BaseLoc="Pages/Page_0/Content.xml"`, "")},
		{"wrong-kind-draw", page, change(attr("DrawParam", draw), attr("DrawParam", media))},
		{"version", "OFD.xml", func(s string) string {
			return strings.Replace(strings.Replace(s, `Version="1.2"`, `Version="9.9"`, 1), `Version="1.0"`, `Version="9.9"`, 1)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			broken := mutateOFDMember(t, data, tt.part, tt.fn)
			if err := validateOFD(broken, 1); err == nil {
				t.Fatal("invalid generated OFD accepted")
			}
		})
	}
}
