package core

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"strings"
)

// XML readers normalize literal CR and CRLF. The shared table writer emits CR
// as-is; archive records need a numeric character reference to keep it exact.
func writeArchiveCatalogXLSX(rows [][]string) ([]byte, error) {
	hasCR := false
	for i, row := range rows {
		for j, cell := range row {
			for _, r := range cell {
				if r == '\r' {
					hasCR = true
				}
				if r < 0x20 && r != '\t' && r != '\n' && r != '\r' || r == 0xfffe || r == 0xffff {
					return nil, fmt.Errorf("第%d行第%d列含 Excel 无法保存的控制字符 U+%04X，请改为导出 CSV；未生成文件", i+1, j+1, r)
				}
			}
		}
	}
	data, err := writeXLSX([]xlsxSheet{{Name: "档案目录", Rows: rows}})
	if err != nil || !hasCR {
		return data, err
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, f := range zr.File {
		if !strings.HasPrefix(f.Name, "xl/worksheets/") || !strings.HasSuffix(f.Name, ".xml") {
			if err = zw.Copy(f); err != nil {
				return nil, err
			}
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		content, err := io.ReadAll(r)
		closeErr := r.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		dst, err := zw.Create(f.Name)
		if err != nil {
			return nil, err
		}
		if _, err = dst.Write(bytes.ReplaceAll(content, []byte{'\r'}, []byte("&#13;"))); err != nil {
			return nil, err
		}
	}
	if err = zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
