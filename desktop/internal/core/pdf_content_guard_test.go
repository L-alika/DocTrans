package core

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"encoding/hex"
	"io"
	"math/rand"
	"testing"

	"github.com/hhrutter/lzw"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

func TestPDFContentGuardLegitimateEncodingChains(t *testing.T) {
	input := []byte("0 0 1 rg 10 12 35 40 re f\nBT (Synthetic) Tj ET\n")
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	if _, e := zw.Write(input); e != nil {
		t.Fatal(e)
	}
	if e := zw.Close(); e != nil {
		t.Fatal(e)
	}
	var a85 bytes.Buffer
	aw := ascii85.NewEncoder(&a85)
	_, _ = aw.Write(z.Bytes())
	_ = aw.Close()
	a85.WriteString("~>")
	hexEncoded := append([]byte(hex.EncodeToString(input)), '>')
	rl := append([]byte{byte(len(input) - 1)}, input...)
	rl = append(rl, 128)
	tests := []struct {
		name    string
		data    []byte
		filters []types.PDFFilter
	}{
		{"plain", input, nil},
		{"hex", hexEncoded, []types.PDFFilter{{Name: "ASCIIHexDecode"}}},
		{"runlength", rl, []types.PDFFilter{{Name: "RunLengthDecode"}}},
		{"flate", z.Bytes(), []types.PDFFilter{{Name: "FlateDecode"}}},
		{"chain", a85.Bytes(), []types.PDFFilter{{Name: "ASCII85Decode"}, {Name: "FlateDecode"}}},
	}
	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			n, e := validatePageStream(types.StreamDict{Raw: c.data, FilterPipeline: c.filters}, pageContentBudget)
			if e != nil || n != int64(len(input)) {
				t.Fatal(n, e)
			}
			if _, e = validatePageStream(types.StreamDict{Raw: c.data, FilterPipeline: c.filters}, int64(len(input)-1)); e == nil {
				t.Fatal("overflow accepted")
			}
			if len(c.filters) > 0 && c.name != "chain" {
				_, e = validatePageStream(types.StreamDict{Raw: c.data[:len(c.data)-1], FilterPipeline: c.filters}, pageContentBudget)
				if e == nil {
					t.Fatal("truncated encoding accepted")
				}
			}
		})
	}
	// PDF-specific EarlyChange variants across width expansion/dictionary
	// clear, using the already pinned encoder independently of guard scanner.
	input = make([]byte, 65536)
	_, _ = rand.New(rand.NewSource(72)).Read(input)
	for _, early := range []int{0, 1} {
		var b bytes.Buffer
		w := lzw.NewWriter(&b, early == 1)
		if _, e := w.Write(input); e != nil {
			t.Fatal(e)
		}
		if e := w.Close(); e != nil {
			t.Fatal(e)
		}
		f := types.PDFFilter{Name: "LZWDecode", DecodeParms: types.Dict{"EarlyChange": types.Integer(early)}}
		actual, e := decodePageFilter(b.Bytes(), f, pageContentBudget)
		if e != nil || !bytes.Equal(actual, input) {
			t.Fatal("valid LZW rejected", early, e, len(actual))
		}
		if _, e = decodePageFilter(b.Bytes()[:b.Len()-2], f, pageContentBudget); e == nil {
			t.Fatal("missing LZW EOD accepted", early)
		}
	}
	if _, e := strictASCIIHex([]byte("F>"), 64); e != nil {
		t.Fatal("legal odd-nibble ASCIIHex", e)
	}
	if _, e := strictASCIIHex([]byte("FF"), 64); e == nil {
		t.Fatal("missing EOD")
	}
	if _, e := boundedContent(bytes.NewReader(input), 32); e == nil {
		t.Fatal("unbounded expansion")
	}
}
func TestPDFContentGuardDamagedFlateNotPermissivelyDecoded(t *testing.T) {
	var b bytes.Buffer
	z := zlib.NewWriter(&b)
	_, _ = io.WriteString(z, "BT (visible text) Tj ET")
	_ = z.Close()
	raw := b.Bytes()[:b.Len()-4] // truncated checksum, while DEFLATE data may still decode
	if _, e := validatePageStream(types.StreamDict{Raw: raw, FilterPipeline: []types.PDFFilter{{Name: "FlateDecode"}}}, pageContentBudget); e == nil {
		t.Fatal("truncated zlib accepted")
	}
}
