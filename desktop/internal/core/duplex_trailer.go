package core

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

var duplexEncryptionUnknown = errors.New("无法可靠确认 PDF 交叉引用或加密状态；请使用可正常打开的未加密扫描文件")
var duplexEncrypted = errors.New("PDF 交叉引用含加密字典，不能交错合并；请使用未加密原件")

func pdfWhitespace(c byte) bool { return c == 0 || c == 9 || c == 10 || c == 12 || c == 13 || c == 32 }
func skipPDFSpace(s []byte) []byte {
	for len(s) > 0 {
		if pdfWhitespace(s[0]) {
			s = s[1:]
			continue
		}
		if s[0] == '%' {
			i := bytes.IndexAny(s, "\r\n")
			if i < 0 {
				return nil
			}
			s = s[i+1:]
			continue
		}
		break
	}
	return s
}
func skipPDFSpaceString(s string) string {
	for len(s) > 0 {
		if pdfWhitespace(s[0]) {
			s = s[1:]
			continue
		}
		if s[0] == '%' {
			i := strings.IndexAny(s, "\r\n")
			if i < 0 {
				return ""
			}
			s = s[i+1:]
			continue
		}
		break
	}
	return s
}
func pdfToken(s *[]byte) string {
	v := skipPDFSpace(*s)
	i := 0
	for i < len(v) && !pdfWhitespace(v[i]) && !strings.ContainsRune("()<>[]{}/%", rune(v[i])) {
		i++
	}
	*s = v[i:]
	return string(v[:i])
}
func pdfUnsigned(s string) (int, error) {
	if s == "" || len(s) > 18 {
		return 0, duplexEncryptionUnknown
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, duplexEncryptionUnknown
		}
	}
	n, e := strconv.Atoi(s)
	if e != nil || n < 0 {
		return 0, duplexEncryptionUnknown
	}
	return n, nil
}

// Shared preflight for PDF rewrites (duplex and page numbering).
// The repository's pdfcpu version recognizes only indirect /Encrypt trailer
// references. An encrypted file with a direct trailer dictionary can otherwise
// get as far as page validation. Inspect only cross-reference trailer
// dictionaries reachable from the terminal startxref, before reading any
// page streams. Never try a password. Unclear or malformed structure fails
// closed rather than scanning arbitrary text/image bytes for keywords.
func checkDuplexEncryption(data []byte) error {
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return duplexEncryptionUnknown
	}
	tail := bytes.TrimRightFunc(data, func(r rune) bool { return r <= 127 && pdfWhitespace(byte(r)) })
	if !bytes.HasSuffix(tail, []byte("%%EOF")) {
		return duplexEncryptionUnknown
	}
	tail = bytes.TrimRightFunc(tail[:len(tail)-5], func(r rune) bool { return r <= 127 && pdfWhitespace(byte(r)) })
	last := bytes.LastIndex(tail, []byte("startxref"))
	if last < 0 || len(tail)-last > 1024 || (last > 0 && !pdfWhitespace(tail[last-1])) {
		return duplexEncryptionUnknown
	}
	offset, e := pdfUnsigned(strings.TrimSpace(string(tail[last+len("startxref"):])))
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	visited := map[int]bool{}
	active := map[int]bool{}
	var walk func(int) error
	walk = func(off int) error {
		if off <= 0 || off >= len(data) || active[off] || len(visited) >= 64 || ctx.Err() != nil {
			return duplexEncryptionUnknown
		}
		if visited[off] {
			return nil
		}
		active[off] = true
		defer delete(active, off)
		end := min(len(data), off+(4<<20))
		// Maximum per cross-reference section is 4 MiB; no search of page
		// content and no fallback xref repair/guessed offsets.
		section := data[off:end]
		token := pdfToken(&section)
		stream := token != "xref"
		if stream {
			if _, e := pdfUnsigned(token); e != nil {
				return e
			}
			if _, e := pdfUnsigned(pdfToken(&section)); e != nil || pdfToken(&section) != "obj" {
				return duplexEncryptionUnknown
			}
		} else {
			for {
				start := pdfToken(&section)
				if start == "trailer" {
					break
				}
				if _, e := pdfUnsigned(start); e != nil {
					return e
				}
				n, e := pdfUnsigned(pdfToken(&section))
				if e != nil || n > 200000 || n > len(section)/3 || ctx.Err() != nil {
					return duplexEncryptionUnknown
				}
				for i := 0; i < n; i++ {
					if _, e = pdfUnsigned(pdfToken(&section)); e != nil {
						return e
					}
					if _, e = pdfUnsigned(pdfToken(&section)); e != nil {
						return e
					}
					t := pdfToken(&section)
					if t != "n" && t != "f" {
						return duplexEncryptionUnknown
					}
				}
			}
		}
		section = skipPDFSpace(section)
		if !bytes.HasPrefix(section, []byte("<<")) {
			return duplexEncryptionUnknown
		}
		line := string(section[2:])
		// Parse only top-level keys/values individually so duplicated keys or
		// an explicit null Encrypt entry can't be silently discarded by the
		// library's relaxed dictionary parser. Name escapes are decoded by
		// pdfcpu's lexical name parser.
		dict := types.NewDict()
		seen := map[string]bool{}
		for {
			if ctx.Err() != nil || len(seen) > 512 {
				return duplexEncryptionUnknown
			}
			line = skipPDFSpaceString(line)
			if strings.HasPrefix(line, ">>") {
				line = line[2:]
				break
			}
			if !strings.HasPrefix(line, "/") {
				return duplexEncryptionUnknown
			}
			k, e := model.ParseObjectContext(ctx, &line)
			if e != nil {
				return duplexEncryptionUnknown
			}
			key, ok := k.(types.Name)
			if !ok {
				return duplexEncryptionUnknown
			}
			if string(key) == "Encrypt" {
				return duplexEncrypted
			}
			if seen[string(key)] {
				return duplexEncryptionUnknown
			}
			seen[string(key)] = true
			v, e := model.ParseObjectContext(ctx, &line)
			if e != nil {
				return duplexEncryptionUnknown
			}
			dict[string(key)] = v
		}
		if stream {
			typ := dict.NameEntry("Type")
			remainder := []byte(line)
			if typ == nil || *typ != "XRef" || pdfToken(&remainder) != "stream" {
				return duplexEncryptionUnknown
			}
		}
		for _, key := range []string{"Prev", "XRefStm"} {
			if v, ok := dict.Find(key); ok {
				n, ok := v.(types.Integer)
				if !ok || int(n) <= 0 {
					return duplexEncryptionUnknown
				}
				if e := walk(int(n)); e != nil {
					return e
				}
			}
		}
		visited[off] = true
		return nil
	}
	return walk(offset)
}
