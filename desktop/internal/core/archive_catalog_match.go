package core

import (
	"fmt"
	"path/filepath"
)

// A name can refer to the same document both in the batch and in stored
// metadata. Count the two sources separately so renaming a record doesn't
// remove the name of its actual batch file.
type catalogAliases map[string]map[string]int

func (a catalogAliases) change(key, id string, delta int) {
	if key == "" || id == "" {
		return
	}
	ids := a[key]
	if ids == nil {
		if delta < 0 {
			return
		}
		ids = map[string]int{}
		a[key] = ids
	}
	ids[id] += delta
	if ids[id] <= 0 {
		delete(ids, id)
	}
	if len(ids) == 0 {
		delete(a, key)
	}
}

// Positions are indexes, not pointers: appending a record may move the slice.
type catalogMatcher struct {
	names, numbers catalogAliases
	positions      map[string]int
	batchIDs       map[string]bool
}

func newCatalogMatcher(records []MetaRecord, batch []File) *catalogMatcher {
	m := &catalogMatcher{catalogAliases{}, catalogAliases{}, map[string]int{}, map[string]bool{}}
	for _, file := range batch {
		if file.Path == "" || m.batchIDs[file.Path] {
			continue
		}
		m.batchIDs[file.Path] = true
		m.names.change(filepath.Base(file.Path), file.Path, 1)
	}
	for i, r := range records {
		if _, duplicate := m.positions[r.DocID]; duplicate {
			m.positions[r.DocID] = -1 // old malformed store; don't choose one arbitrarily
		} else {
			m.positions[r.DocID] = i
		}
		m.names.change(r.FileName, r.DocID, 1)
		m.numbers.change(trimOrEmpty(r.Values["danghao"]), r.DocID, 1)
	}
	return m
}

func onlyCatalogID(ids map[string]int) string {
	if len(ids) == 1 {
		for id := range ids {
			return id
		}
	}
	return ""
}

// An explicitly supplied ID is never substituted. Equal file names are
// valid for different IDs (e.g. scans in two folders). A conflicting
// existing archive number, however, must not be assigned to another ID.
func (m *catalogMatcher) resolve(id, name, number string) (string, string) {
	numbers, names := m.numbers[number], m.names[name]
	switch {
	case id != "":
		if len(numbers) != 0 && numbers[id] == 0 {
			return "", fmt.Sprintf("文档ID与档号 %s 的现有记录冲突，请核对这两列", number)
		}
		return id, ""
	case len(numbers) > 1:
		return "", fmt.Sprintf("匹配歧义：档号 %s 对应 %d 个文档，请补文档ID", number, len(numbers))
	case len(numbers) == 1:
		target := onlyCatalogID(numbers)
		if len(names) != 0 && names[target] == 0 {
			return "", fmt.Sprintf("档号 %s 与文件名 %s 指向不同文档，匹配冲突，请核对或补文档ID", number, name)
		}
		return target, ""
	case len(names) > 1:
		return "", fmt.Sprintf("匹配歧义：文件名 %s 对应 %d 个文档，请补文档ID", name, len(names))
	case len(names) == 1:
		return onlyCatalogID(names), ""
	case name != "":
		id = "file:" + name
	case number != "":
		id = "danghao:" + number
	default:
		return "", "无文件名/档号/文档ID，无法著录"
	}
	// A generated ID may have survived an earlier rename or renumbering.
	// Equal storage keys alone do not prove the row is that document.
	if _, exists := m.positions[id]; exists || m.batchIDs[id] {
		return "", "新记录标识与已有文档冲突，请补文档ID"
	}
	return id, ""
}
