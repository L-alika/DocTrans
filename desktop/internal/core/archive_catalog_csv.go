package core

// CSV has no cell type. Only our explicit marker plus a matching per-cell
// checksum permits removing a display prefix. An edited or external value
// stays literal. The marker contains no original text: redaction doesn't leave
// a recoverable copy of a field in another column.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const catalogCSVMarker = "DocTrans 文本保护 v2"
const catalogCSVStamp = "DTCSV2"

var quoteCatalogCR = strings.NewReplacer("\\", "\\\\", "\r", "\\r")
var unquoteCatalogCR = strings.NewReplacer("\\\\", "\\", "\\r", "\r")

func catalogCSVProtected(s string) (string, bool) {
	first, _ := utf8.DecodeRuneInString(s)
	if s == "" || (!strings.ContainsRune("'=+-@", first) && !unicode.IsSpace(first) && !unicode.IsControl(first) &&
		!strings.Contains(s, "\r") && s == strings.TrimRightFunc(s, unicode.IsSpace)) {
		return s, false
	}
	// Prevent formula interpretation; encode carriage returns before RFC CSV
	// readers normalize CRLF. Only a matching marker reverses this step.
	return "'" + quoteCatalogCR.Replace(s), true
}

func catalogCellTag(label, encoded string) string {
	sum := sha256.Sum256([]byte(strconv.Itoa(len(label)) + ":" + label + encoded))
	return hex.EncodeToString(sum[:12])
}

func catalogCSV(rows [][]string) []byte {
	// Match the old, interoperable CSV (including BOM) for plain documents.
	var out strings.Builder
	out.WriteString("\uFEFF")
	if len(rows) == 0 {
		return []byte(out.String())
	}
	head := append([]string(nil), rows[0]...)
	var headerTags []string
	marked := false
	for i, v := range head {
		if enc, ok := catalogCSVProtected(v); ok {
			head[i] = enc
			headerTags = append(headerTags, catalogCellTag("", enc))
			marked = true
		}
	}
	// A custom field can literally be named like our marker. Even a plain
	// export needs a separate marker in that rare case so its values survive.
	for _, h := range head {
		if _, reserved := catalogHeaderMarker(h); reserved {
			marked = true
			break
		}
	}
	if !marked {
		for _, row := range rows[1:] {
			for _, v := range row {
				if _, ok := catalogCSVProtected(v); ok {
					marked = true
					break
				}
			}
			if marked {
				break
			}
		}
	}
	marker := catalogCSVMarker
	if marked {
		// A custom label may have the same wording. Generate a disjoint header.
		taken := map[string]bool{}
		for _, v := range rows[0] {
			taken[v] = true
		}
		for _, v := range head {
			taken[v] = true
		}
		for n := 1; ; n++ {
			marker = catalogCSVMarker
			if n > 1 {
				marker += " #" + strconv.Itoa(n)
			}
			if len(headerTags) > 0 {
				marker += " | " + strings.Join(headerTags, ".")
			}
			if !taken[marker] {
				break
			}
		}
	}
	write := func(row []string) {
		for i, v := range row {
			if i > 0 {
				out.WriteByte(',')
			}
			out.WriteString(csvCell(v))
		}
		out.WriteString("\r\n")
	}
	if marked {
		head = append(head, marker)
	}
	write(head)
	for _, src := range rows[1:] {
		if !marked {
			write(src)
			continue
		}
		// Reordered columns still work: bind each tag to the encoded field label.
		row := make([]string, len(head))
		var tags []string
		for j, v := range src {
			if j >= len(head)-1 {
				break
			}
			encoded, shield := catalogCSVProtected(v)
			row[j] = encoded
			if shield {
				tags = append(tags, catalogCellTag(head[j], encoded))
			}
		}
		row[len(row)-1] = catalogCSVStamp
		if len(tags) > 0 {
			row[len(row)-1] += ":" + strings.Join(tags, ".")
		}
		write(row)
	}
	return []byte(out.String())
}

func parseCatalogTags(data string) (map[string]bool, bool) {
	tags := map[string]bool{}
	if data == "" {
		return tags, true
	}
	for _, part := range strings.Split(data, ".") {
		if len(part) != 24 {
			return nil, false
		}
		if _, err := hex.DecodeString(part); err != nil {
			return nil, false
		}
		tags[part] = true
	}
	return tags, true
}

func catalogHeaderMarker(s string) (map[string]bool, bool) {
	base, tagText, _ := strings.Cut(s, " | ")
	if base != catalogCSVMarker {
		n, ok := strings.CutPrefix(base, catalogCSVMarker+" #")
		i, err := strconv.Atoi(n)
		if !ok || err != nil || i < 2 || strconv.Itoa(i) != n {
			return nil, false
		}
	}
	return parseCatalogTags(tagText)
}

func catalogRowMarker(s string) (map[string]bool, bool) {
	if s == catalogCSVStamp {
		return map[string]bool{}, true
	}
	rest, ok := strings.CutPrefix(s, catalogCSVStamp+":")
	if !ok || rest == "" {
		return nil, false
	}
	return parseCatalogTags(rest)
}

// The marker is removed before importing any mapped field. Ordinary third-party
// CSVs (including an unmarked old export) are never heuristically unquoted.
func restoreCatalogCSV(rows [][]string, t *MetaTemplate) ([][]string, []string, error) {
	if len(rows) == 0 {
		return rows, nil, nil
	}
	header := rows[0]
	marker := -1
	var headerTags map[string]bool
	var colliding string
	for i, h := range header {
		hTags, ok := catalogHeaderMarker(h)
		if !ok {
			continue
		}
		declared := len(rows) == 1 && len(hTags) > 0
		for _, r := range rows[1:] {
			if i < len(r) {
				if _, ok := catalogRowMarker(r[i]); ok {
					declared = true
					break
				}
			}
		}
		if !declared {
			continue
		}
		knownField := false
		for _, f := range t.Fields {
			if f.Key == h || f.Label == h {
				knownField = true
				break
			}
		}
		if knownField {
			colliding = h
			continue
		}
		if marker != -1 {
			return nil, nil, fmt.Errorf("第1行表头：有多个文本保护标记，未导入")
		}
		marker, headerTags = i, hTags
	}
	if marker < 0 {
		if colliding != "" {
			return nil, nil, fmt.Errorf("第1行表头：文本保护标记与自定义字段「%s」冲突，请核对表格，未导入", colliding)
		}
		return rows, nil, nil
	}
	remove := func(row []string) []string {
		if marker < len(row) {
			return append(row[:marker:marker], row[marker+1:]...)
		}
		return row
	}
	originalHeader := append([]string(nil), header...)
	for j, v := range header {
		if j != marker && strings.HasPrefix(v, "'") && headerTags[catalogCellTag("", v)] {
			header[j] = unquoteCatalogCR.Replace(v[1:])
		}
	}
	rows[0] = remove(header)
	var issues []string
	for i, r := range rows[1:] {
		if marker < len(r) {
			tags, valid := catalogRowMarker(r[marker])
			if valid {
				for j, v := range r {
					if j >= len(originalHeader) || j == marker || !strings.HasPrefix(v, "'") {
						continue
					}
					tag := catalogCellTag(originalHeader[j], v)
					if tags[tag] {
						r[j] = unquoteCatalogCR.Replace(v[1:])
						delete(tags, tag)
					}
				}
				if len(tags) > 0 {
					issues = append(issues, fmt.Sprintf("第%d行部分文本或列名已编辑，已按当前单元格原文导入", i+2))
				}
			} else if r[marker] != "" {
				issues = append(issues, fmt.Sprintf("第%d行文本保护标记无效，已按原文导入", i+2))
			}
		}
		rows[i+1] = remove(r)
	}
	return rows, issues, nil
}
