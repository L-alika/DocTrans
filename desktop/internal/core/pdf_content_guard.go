package core

import (
	"bytes"
	"compress/zlib"
	"encoding/ascii85"
	"errors"
	"fmt"
	"io"

	"github.com/hhrutter/lzw"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

const pageContentBudget int64 = 64 << 20

var contentLimit = errors.New("单页解码内容超过 64 MiB")

func boundedContent(r io.Reader, limit int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(r, limit+1))
	if e != nil {
		return nil, e
	}
	if int64(len(b)) > limit {
		return nil, contentLimit
	}
	return b, nil
}
func hexValue(c byte) (byte, bool) {
	switch {
	case '0' <= c && c <= '9':
		return c - '0', true
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10, true
	case 'A' <= c && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}
func strictASCIIHex(b []byte, limit int64) ([]byte, error) {
	out := make([]byte, 0, min(len(b)/2, int(limit)))
	var high byte
	odd := false
	for i, c := range b {
		if pdfWhitespace(c) {
			continue
		}
		if c == '>' {
			if odd {
				if int64(len(out)) >= limit {
					return nil, contentLimit
				}
				out = append(out, high<<4)
			}
			for _, tail := range b[i+1:] {
				if !pdfWhitespace(tail) {
					return nil, errors.New("ASCIIHex 结束标记后含非空白数据")
				}
			}
			return out, nil
		}
		v, ok := hexValue(c)
		if !ok {
			return nil, errors.New("ASCIIHex 内容流含无效字符")
		}
		if !odd {
			high = v
			odd = true
		} else {
			if int64(len(out)) >= limit {
				return nil, contentLimit
			}
			out = append(out, high<<4|v)
			odd = false
		}
	}
	return nil, errors.New("ASCIIHex 内容流缺少结束标记")
}
func strictRunLength(b []byte, limit int64) ([]byte, error) {
	var out []byte
	for i := 0; i < len(b); {
		n := int(b[i])
		i++
		if n == 128 {
			return out, nil
		}
		if n < 128 {
			count := n + 1
			if count > len(b)-i {
				return nil, io.ErrUnexpectedEOF
			}
			if int64(len(out)+count) > limit {
				return nil, contentLimit
			}
			out = append(out, b[i:i+count]...)
			i += count
		} else {
			count := 257 - n
			if i >= len(b) {
				return nil, io.ErrUnexpectedEOF
			}
			if int64(len(out)+count) > limit {
				return nil, contentLimit
			}
			for j := 0; j < count; j++ {
				out = append(out, b[i])
			}
			i++
		}
	}
	return nil, errors.New("RunLength 内容流缺少结束标记")
}

// The pinned PDF LZW decoder deliberately accepts missing EOD as EOF. Check
// the stream's code widths/end marker first, then use that same existing
// decoder for bounded decompression. No new compression dependency.
func checkLZWEnd(data []byte, early int) error {
	width, hi, last := 9, 257, false
	pos := 0
	for pos+width <= len(data)*8 {
		code := 0
		for k := 0; k < width; k++ {
			at := pos + k
			code = code<<1 | int((data[at/8]>>uint(7-at%8))&1)
		}
		pos += width
		if code == 256 {
			width, hi, last = 9, 257, false
			continue
		}
		if code == 257 {
			return nil
		}
		if code >= 258 && (code > hi || code == hi && !last) {
			return errors.New("LZW 内容流字典代码无效")
		}
		last = true
		hi++
		if hi+early >= 1<<width {
			if width < 12 {
				width++
			} else {
				last = false
				hi = min(hi, 4095)
			}
		}
	}
	return errors.New("LZW 内容流缺少结束标记")
}
func contentParam(d types.Dict, name string, def int) (int, error) {
	v, ok := d.Find(name)
	if !ok || v == nil {
		return def, nil
	}
	n, ok := v.(types.Integer)
	if !ok {
		return 0, errors.New("无法核实 PDF 内容流解码参数")
	}
	return int(n), nil
}
func decodePageFilter(data []byte, f types.PDFFilter, limit int64) ([]byte, error) {
	switch f.Name {
	case "ASCIIHexDecode", "AHx":
		return strictASCIIHex(data, limit)
	case "ASCII85Decode", "A85":
		b := bytes.TrimRightFunc(data, func(r rune) bool { return r <= 127 && pdfWhitespace(byte(r)) })
		if !bytes.HasSuffix(b, []byte("~>")) {
			return nil, errors.New("ASCII85 内容流缺少结束标记")
		}
		return boundedContent(ascii85.NewDecoder(bytes.NewReader(b[:len(b)-2])), limit)
	case "RunLengthDecode", "RL":
		return strictRunLength(data, limit)
	case "FlateDecode", "Fl", "LZWDecode", "LZW":
		p, e := contentParam(f.DecodeParms, "Predictor", 1)
		if e != nil {
			return nil, e
		}
		// Predictors are normally image-specific. This guard examines page
		// instructions, not image resources; unsupported predictive page
		// instruction streams cannot be called verified.
		if p != 1 {
			return nil, errors.New("暂无法核实采用预测编码的页面指令流")
		}
		if f.Name == "LZWDecode" || f.Name == "LZW" {
			early, e := contentParam(f.DecodeParms, "EarlyChange", 1)
			if e != nil || early != 0 && early != 1 {
				return nil, errors.New("LZW EarlyChange 参数无效")
			}
			if e = checkLZWEnd(data, early); e != nil {
				return nil, e
			}
			r := lzw.NewReader(bytes.NewReader(data), early == 1)
			defer r.Close()
			return boundedContent(r, limit)
		}
		r, e := zlib.NewReader(bytes.NewReader(data))
		if e != nil {
			return nil, e
		}
		defer r.Close()
		return boundedContent(r, limit)
	default:
		return nil, fmt.Errorf("暂无法核实页面指令流编码 %q", f.Name)
	}
}
func decodeCheckedPageStream(s types.StreamDict, remaining int64) ([]byte, error) {
	if int64(len(s.Raw)) > pageContentBudget*2 {
		return nil, contentLimit
	}
	// Validate encoded bytes directly rather than the library's decoded cache:
	// its permissive Flate decoder can swallow truncation and cache partial text.
	data := s.Raw
	if len(data) == 0 && s.StreamLength != nil && *s.StreamLength > 0 {
		return nil, errors.New("页面内容流数据缺失")
	}
	for _, f := range s.FilterPipeline {
		var e error
		data, e = decodePageFilter(data, f, pageContentBudget)
		if e != nil {
			if errors.Is(e, io.ErrUnexpectedEOF) || errors.Is(e, io.EOF) {
				return nil, errors.New("页面压缩内容流提前结束")
			}
			if errors.Is(e, zlib.ErrChecksum) {
				return nil, errors.New("页面压缩内容流校验失败")
			}
			if errors.Is(e, zlib.ErrHeader) {
				return nil, errors.New("页面压缩内容流头部无效")
			}
			return nil, e
		}
	}
	if int64(len(data)) > remaining {
		return nil, contentLimit
	}
	return data, nil
}

func validatePageStream(s types.StreamDict, remaining int64) (int64, error) {
	b, e := decodeCheckedPageStream(s, remaining)
	return int64(len(b)), e
}

// Existing read-only index/QC checks and all rewrite preflights use the same
// bounded page-instruction integrity test. Missing Contents is a legal blank
// page; a present but unresolved/malformed stream is not. Images themselves
// (JPEG/CCITT/JBIG2, etc.) are not decoded by this check.
func checkIndexPageContent(ctx *model.Context, n int) error {
	remaining := pageContentBudget
	return checkPageContentBudget(ctx, n, &remaining)
}

// Charge top-level streams and actually invoked Form streams to one page
// budget. The PDF Contents array can retain its operand/graphics context
// across entries, so parse the decoded sequence together, not per object.
func checkPageContentBudget(ctx *model.Context, n int, remaining *int64) error {
	d, _, attrs, e := ctx.PageDict(n, false)
	if e != nil {
		return e
	}
	if d == nil || attrs == nil {
		return errors.New("缺少页面")
	}
	obj, ok := d.Find("Contents")
	if !ok || obj == nil {
		return nil
	}
	v, e := ctx.Dereference(obj)
	if e != nil {
		return e
	}
	if v == nil {
		return errors.New("缺少页面内容流")
	}
	var content bytes.Buffer
	check := func(s types.StreamDict) error {
		data, e := decodeCheckedPageStream(s, *remaining)
		if e != nil {
			return e
		}
		*remaining -= int64(len(data))
		if attrs.Resources != nil {
			if raw, ok := attrs.Resources.Find("XObject"); ok && raw != nil {
				content.Write(data)
				content.WriteByte('\n')
			}
		}
		return nil
	}
	switch x := v.(type) {
	case types.StreamDict:
		if e = check(x); e != nil {
			return e
		}
	case types.Array:
		if len(x) > formInvocationLimit {
			return errors.New("页面内容流数量超过安全上限")
		}
		for _, ref := range x {
			sd, _, e := ctx.DereferenceStreamDict(ref)
			if e != nil {
				return e
			}
			if sd == nil {
				return errors.New("页面引用的内容流缺失")
			}
			if e = check(*sd); e != nil {
				return e
			}
		}
	default:
		return errors.New("页面内容类型不受支持")
	}
	count := 0
	return checkInvokedForms(ctx, content.Bytes(), attrs.Resources, remaining, map[types.IndirectRef]bool{}, 0, &count)
}
