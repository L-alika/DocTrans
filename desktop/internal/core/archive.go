package core

// Archive business features ported from the old Java MetadataService:
// metadata templates (CRUD, builtin 档案常用模板), batch cataloguing
// with archive-number extraction, field validation, and catalog
// import/export as CSV/XLSX. Storage keeps the old file names and JSON
// field names (metadata-templates.json / doc-metadata.json in the user
// data directory) so the formats stay recognizable; one addition is
// the field maxLength rule the old version lacked.
//
// The Go desktop has no document registry, so a record's docId is the
// file's absolute path for batch-catalogued files. Catalog import
// matches by 文档ID, then unique 档号, then unique 文件名 (against the
// current batch and existing records); rows that match nothing become
// new records instead of being dropped, so an exported catalog can be
// re-imported into an empty store without losing fields. Ambiguous
// rows are skipped and reported per row, as in the old version.

import (
	"bytes"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/transform"
)

// MetaField is one template field. Type: TEXT / DATE / ENUM / NUMBER.
type MetaField struct {
	Key          string   `json:"key"`
	Label        string   `json:"label"`
	Type         string   `json:"type"`
	Required     bool     `json:"required"`
	DefaultValue string   `json:"defaultValue,omitempty"`
	Options      []string `json:"options,omitempty"`
	MaxLength    int      `json:"maxLength,omitempty"`
}

type MetaTemplate struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Builtin     bool        `json:"builtin"`
	Fields      []MetaField `json:"fields"`
}

// MetaRecord is one catalogued document.
type MetaRecord struct {
	DocID      string            `json:"docId"`
	FileName   string            `json:"fileName"`
	TemplateID string            `json:"templateId"`
	Values     map[string]string `json:"values"`
	UpdatedAt  string            `json:"updatedAt"`
}

// MetaIssue is one validation problem, reported per record/row.
type MetaIssue struct {
	DocID    string
	FileName string
	FieldKey string
	Label    string
	Message  string
}

func builtinTemplate() MetaTemplate {
	f := func(key, label, typ string, required bool, def string, opts ...string) MetaField {
		return MetaField{Key: key, Label: label, Type: typ, Required: required, DefaultValue: def, Options: opts}
	}
	return MetaTemplate{
		ID: "builtin-archive", Name: "档案常用模板", Builtin: true,
		Description: "按档案行业惯例的文书档案著录字段，可复制后增删改",
		Fields: []MetaField{
			f("title", "题名", "TEXT", true, ""),
			f("danghao", "档号", "TEXT", true, ""),
			f("quanzongHao", "全宗号", "TEXT", false, ""),
			f("muluHao", "目录号", "TEXT", false, ""),
			f("anjuanHao", "案卷号", "TEXT", false, ""),
			f("jianHao", "件号", "TEXT", false, ""),
			f("responsible", "责任者", "TEXT", false, ""),
			f("docDate", "成文日期", "DATE", false, ""),
			f("retention", "保管期限", "ENUM", true, "定期30年", "永久", "定期30年", "定期10年"),
			f("securityLevel", "密级", "ENUM", false, "公开", "公开", "内部", "秘密", "机密"),
			f("pageCount", "页数", "NUMBER", false, ""),
			f("remark", "备注", "TEXT", false, ""),
		},
	}
}

// ---- store ----

var archiveMu sync.Mutex

type archiveStore struct {
	dir       string
	templates []MetaTemplate
	records   []MetaRecord
}

func loadArchiveStore(dir string) (*archiveStore, error) {
	s := &archiveStore{dir: dir}
	read := func(name string, target any) error {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, target); err != nil {
			return fmt.Errorf("%s 无法读取，请备份后检查：%w", name, err)
		}
		return nil
	}
	if err := read("metadata-templates.json", &s.templates); err != nil {
		return nil, err
	}
	if err := read("doc-metadata.json", &s.records); err != nil {
		return nil, err
	}
	if len(s.templates) == 0 {
		s.templates = []MetaTemplate{builtinTemplate()}
		if err := s.saveTemplates(); err != nil {
			return nil, err
		}
	}
	for i := range s.records {
		if s.records[i].Values == nil {
			s.records[i].Values = map[string]string{}
		}
	}
	return s, nil
}

func (s *archiveStore) writeAtomic(name string, value any) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, name+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(value); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(s.dir, name))
}

func (s *archiveStore) saveTemplates() error {
	return s.writeAtomic("metadata-templates.json", s.templates)
}

func (s *archiveStore) saveRecords() error {
	return s.writeAtomic("doc-metadata.json", s.records)
}

func (s *archiveStore) template(id string) *MetaTemplate {
	for i := range s.templates {
		if s.templates[i].ID == id {
			return &s.templates[i]
		}
	}
	return nil
}

func (s *archiveStore) record(docID string) *MetaRecord {
	for i := range s.records {
		if s.records[i].DocID == docID {
			return &s.records[i]
		}
	}
	return nil
}

// ---- template CRUD ----

var metaKeyRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

func validateTemplate(t MetaTemplate) error {
	if strings.TrimSpace(t.Name) == "" {
		return errors.New("模板名称不能为空")
	}
	if len(t.Fields) == 0 {
		return errors.New("模板至少要有一个字段")
	}
	keys, labels := map[string]bool{}, map[string]bool{}
	for _, f := range t.Fields {
		if !metaKeyRe.MatchString(f.Key) {
			return fmt.Errorf("字段 key 不合法（字母开头，字母/数字/下划线）: %s", f.Key)
		}
		if keys[f.Key] {
			return fmt.Errorf("字段 key 重名: %s", f.Key)
		}
		keys[f.Key] = true
		label := strings.TrimSpace(f.Label)
		if label == "" {
			return fmt.Errorf("字段名不能为空: %s", f.Key)
		}
		if labels[label] {
			return fmt.Errorf("字段名重名: %s", f.Label)
		}
		labels[label] = true
		switch f.Type {
		case "TEXT", "DATE", "ENUM", "NUMBER":
		default:
			return fmt.Errorf("字段类型不合法（TEXT/DATE/ENUM/NUMBER）: %s", f.Label)
		}
		if f.MaxLength < 0 {
			return fmt.Errorf("字段最大长度无效: %s", f.Label)
		}
		if f.Type == "ENUM" {
			if len(f.Options) == 0 {
				return fmt.Errorf("枚举字段必须有选项: %s", f.Label)
			}
			seen := map[string]bool{}
			for _, opt := range f.Options {
				if strings.TrimSpace(opt) == "" || seen[opt] {
					return fmt.Errorf("枚举选项不能为空或重复: %s", f.Label)
				}
				seen[opt] = true
			}
		}
		if strings.TrimSpace(f.DefaultValue) != "" {
			if err := checkMetaValue(f, strings.TrimSpace(f.DefaultValue)); err != "" {
				return fmt.Errorf("默认值不合法（%s）: %s", f.Label, err)
			}
		}
	}
	return nil
}

// checkMetaValue returns "" when valid, else the problem, mirroring
// the old checkValue plus the length rule.
func checkMetaValue(f MetaField, v string) string {
	if f.MaxLength > 0 && utf8.RuneCountInString(v) > f.MaxLength {
		return fmt.Sprintf("超过最大长度 %d 字: %s", f.MaxLength, v)
	}
	switch f.Type {
	case "DATE":
		if parseMetaDate(v) == "" {
			return "日期格式应为 yyyy-MM-dd: " + v
		}
	case "NUMBER":
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return "不是数字: " + v
		}
	case "ENUM":
		for _, opt := range f.Options {
			if opt == v {
				return ""
			}
		}
		return "不在枚举选项内: " + v
	}
	return ""
}

// parseMetaDate accepts yyyy-MM-dd, yyyy/MM/dd and yyyyMMdd strictly
// (2024-02-31 is rejected) and returns the normalized form.
func parseMetaDate(v string) string {
	for _, layout := range []string{"2006-01-02", "2006/01/02", "20060102"} {
		if t, err := time.Parse(layout, v); err == nil && t.Format(layout) == v {
			return t.Format("2006-01-02")
		}
	}
	return ""
}

func ArchiveTemplates(dir string) ([]MetaTemplate, error) {
	archiveMu.Lock()
	defer archiveMu.Unlock()
	s, err := loadArchiveStore(dir)
	if err != nil {
		return nil, err
	}
	return s.templates, nil
}

// SaveArchiveTemplate creates (empty ID) or updates a template. The
// builtin flag of an existing template is preserved, as in the old
// version; new templates are never builtin.
func SaveArchiveTemplate(dir string, in MetaTemplate) (MetaTemplate, error) {
	if err := validateTemplate(in); err != nil {
		return MetaTemplate{}, err
	}
	archiveMu.Lock()
	defer archiveMu.Unlock()
	s, err := loadArchiveStore(dir)
	if err != nil {
		return MetaTemplate{}, err
	}
	if strings.TrimSpace(in.ID) == "" {
		var raw [16]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return MetaTemplate{}, err
		}
		in.ID = hex.EncodeToString(raw[:])
		in.Builtin = false
		s.templates = append(s.templates, in)
	} else if existing := s.template(in.ID); existing != nil {
		in.Builtin = existing.Builtin
		*existing = in
	} else {
		in.Builtin = false
		s.templates = append(s.templates, in)
	}
	if err := s.saveTemplates(); err != nil {
		return MetaTemplate{}, err
	}
	return in, nil
}

func DeleteArchiveTemplate(dir, id string) error {
	archiveMu.Lock()
	defer archiveMu.Unlock()
	s, err := loadArchiveStore(dir)
	if err != nil {
		return err
	}
	for i, t := range s.templates {
		if t.ID == id {
			if t.Builtin {
				return errors.New("内置模板不能删除，可复制后修改")
			}
			s.templates = append(s.templates[:i], s.templates[i+1:]...)
			return s.saveTemplates()
		}
	}
	return fmt.Errorf("模板不存在: %s", id)
}

// ---- records & validation ----

func ArchiveRecords(dir, templateID string) ([]MetaRecord, error) {
	archiveMu.Lock()
	defer archiveMu.Unlock()
	s, err := loadArchiveStore(dir)
	if err != nil {
		return nil, err
	}
	var out []MetaRecord
	for _, r := range s.records {
		if templateID == "" || r.TemplateID == templateID {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].FileName != out[j].FileName {
			return out[i].FileName < out[j].FileName
		}
		return out[i].DocID < out[j].DocID
	})
	if out == nil {
		out = []MetaRecord{}
	}
	return out, nil
}

func nowStamp() string { return time.Now().Format("2006-01-02 15:04:05") }

func trimOrEmpty(v string) string { return strings.TrimSpace(v) }

// SaveArchiveRecord upserts one record's values for a template.
// Unknown keys are dropped; empty values clear the field. It returns
// the record plus its validation issues (saving never blocks on
// validation, matching the old behaviour of reporting after apply).
func SaveArchiveRecord(dir, docID, fileName, templateID string, values map[string]string) (MetaRecord, []MetaIssue, error) {
	archiveMu.Lock()
	defer archiveMu.Unlock()
	s, err := loadArchiveStore(dir)
	if err != nil {
		return MetaRecord{}, nil, err
	}
	t := s.template(templateID)
	if t == nil {
		return MetaRecord{}, nil, fmt.Errorf("模板不存在: %s", templateID)
	}
	if strings.TrimSpace(docID) == "" {
		return MetaRecord{}, nil, errors.New("文档标识不能为空")
	}
	rec := s.record(docID)
	if rec == nil {
		s.records = append(s.records, MetaRecord{DocID: docID, Values: map[string]string{}})
		rec = &s.records[len(s.records)-1]
	}
	rec.TemplateID = t.ID
	if fileName != "" {
		rec.FileName = fileName
	}
	for _, f := range t.Fields {
		if v, ok := values[f.Key]; ok {
			if v = trimOrEmpty(v); v == "" {
				delete(rec.Values, f.Key)
			} else {
				rec.Values[f.Key] = v
			}
		}
	}
	rec.UpdatedAt = nowStamp()
	if err := s.saveRecords(); err != nil {
		return MetaRecord{}, nil, err
	}
	return *rec, s.validateRecords(t, []string{docID}), nil
}

func DeleteArchiveRecord(dir, docID string) error {
	archiveMu.Lock()
	defer archiveMu.Unlock()
	s, err := loadArchiveStore(dir)
	if err != nil {
		return err
	}
	for i, r := range s.records {
		if r.DocID == docID {
			s.records = append(s.records[:i], s.records[i+1:]...)
			return s.saveRecords()
		}
	}
	return errors.New("著录记录不存在")
}

// validateRecords checks required/type/length per field and duplicate
// 档号 across all records, as the old validate() did.
func (s *archiveStore) validateRecords(t *MetaTemplate, docIDs []string) []MetaIssue {
	byDanghao := map[string][]string{}
	for _, r := range s.records {
		if dh := trimOrEmpty(r.Values["danghao"]); dh != "" {
			byDanghao[dh] = append(byDanghao[dh], r.DocID)
		}
	}
	var targets []MetaRecord
	if len(docIDs) == 0 {
		for _, r := range s.records {
			if r.TemplateID == t.ID {
				targets = append(targets, r)
			}
		}
	} else {
		for _, id := range docIDs {
			if r := s.record(id); r != nil {
				targets = append(targets, *r)
			} else {
				targets = append(targets, MetaRecord{DocID: id, Values: map[string]string{}})
			}
		}
	}
	issues := []MetaIssue{}
	for _, r := range targets {
		for _, f := range t.Fields {
			v := trimOrEmpty(r.Values[f.Key])
			if v == "" {
				if f.Required {
					issues = append(issues, MetaIssue{r.DocID, r.FileName, f.Key, f.Label, "必填缺失"})
				}
				continue
			}
			if msg := checkMetaValue(f, v); msg != "" {
				issues = append(issues, MetaIssue{r.DocID, r.FileName, f.Key, f.Label, msg})
			}
		}
		if dh := trimOrEmpty(r.Values["danghao"]); dh != "" && len(byDanghao[dh]) > 1 {
			issues = append(issues, MetaIssue{r.DocID, r.FileName, "danghao", "档号", "档号重复: " + dh})
		}
	}
	return issues
}

func ValidateArchive(dir, templateID string) ([]MetaIssue, error) {
	archiveMu.Lock()
	defer archiveMu.Unlock()
	s, err := loadArchiveStore(dir)
	if err != nil {
		return nil, err
	}
	t := s.template(templateID)
	if t == nil {
		return nil, fmt.Errorf("模板不存在: %s", templateID)
	}
	return s.validateRecords(t, nil), nil
}

// ---- batch cataloguing ----

type ApplyResult struct {
	Applied int
	Skipped []string
	Issues  []MetaIssue
	Message string
}

// extractArchiveNumber splits a source string by a pattern like
// {quanzongHao}-{muluHao}-{anjuanHao}-{jianHao}; on success the whole
// source also fills danghao. Ported from the old extract().
var extractPlaceholder = regexp.MustCompile(`\{([A-Za-z][A-Za-z0-9_]*)\}`)

func extractArchiveNumber(source, pattern string) map[string]string {
	out := map[string]string{}
	locs := extractPlaceholder.FindAllStringSubmatchIndex(pattern, -1)
	if len(locs) == 0 {
		return out
	}
	var regex strings.Builder
	regex.WriteString("^")
	var keys []string
	last := 0
	for _, loc := range locs {
		regex.WriteString(regexp.QuoteMeta(pattern[last:loc[0]]))
		regex.WriteString("(.+?)")
		keys = append(keys, pattern[loc[2]:loc[3]])
		last = loc[1]
	}
	regex.WriteString(regexp.QuoteMeta(pattern[last:]) + "$")
	m := regexp.MustCompile(regex.String()).FindStringSubmatch(strings.TrimSpace(source))
	if m == nil {
		return out
	}
	for i, key := range keys {
		out[key] = strings.TrimSpace(m[i+1])
	}
	if _, ok := out["danghao"]; !ok {
		out["danghao"] = strings.TrimSpace(source)
	}
	return out
}

// ApplyMetadata batch-catalogues files: template defaults < common
// values < archive-number extraction from the file name. Existing
// values are kept unless overwrite is set. Originals are untouched.
func ApplyMetadata(dir, templateID string, files []File, common map[string]string, extractPattern string, overwrite bool) (ApplyResult, error) {
	if len(files) == 0 {
		return ApplyResult{}, errors.New("请先添加文件")
	}
	archiveMu.Lock()
	defer archiveMu.Unlock()
	s, err := loadArchiveStore(dir)
	if err != nil {
		return ApplyResult{}, err
	}
	t := s.template(templateID)
	if t == nil {
		return ApplyResult{}, fmt.Errorf("模板不存在: %s", templateID)
	}
	result := ApplyResult{Skipped: []string{}}
	var docIDs []string
	for _, file := range files {
		rec := s.record(file.Path)
		if rec == nil {
			s.records = append(s.records, MetaRecord{DocID: file.Path, Values: map[string]string{}})
			rec = &s.records[len(s.records)-1]
		}
		rec.TemplateID = t.ID
		rec.FileName = filepath.Base(file.Path)
		incoming := map[string]string{}
		for _, f := range t.Fields {
			if v := trimOrEmpty(f.DefaultValue); v != "" {
				incoming[f.Key] = v
			}
			if v := trimOrEmpty(common[f.Key]); v != "" {
				incoming[f.Key] = v
			}
		}
		if pattern := strings.TrimSpace(extractPattern); pattern != "" {
			stem := strings.TrimSuffix(filepath.Base(file.Path), filepath.Ext(file.Path))
			extracted := extractArchiveNumber(stem, pattern)
			if len(extracted) == 0 {
				result.Skipped = append(result.Skipped, filepath.Base(file.Path)+"（档号提取未匹配）")
			}
			for k, v := range extracted {
				incoming[k] = v
			}
		}
		for k, v := range incoming {
			if overwrite || trimOrEmpty(rec.Values[k]) == "" {
				rec.Values[k] = v
			}
		}
		rec.UpdatedAt = nowStamp()
		docIDs = append(docIDs, file.Path)
		result.Applied++
	}
	if err := s.saveRecords(); err != nil {
		return ApplyResult{}, err
	}
	result.Issues = s.validateRecords(t, docIDs)
	result.Message = fmt.Sprintf("已著录 %d 个文件，校验问题 %d 项", result.Applied, len(result.Issues))
	return result, nil
}

// ---- catalog export / import ----

func catalogRows(t *MetaTemplate, records []MetaRecord) [][]string {
	head := []string{"文件名", "文档ID"}
	for _, f := range t.Fields {
		head = append(head, f.Label)
	}
	rows := [][]string{head}
	for _, rec := range records {
		row := []string{rec.FileName, rec.DocID}
		for _, f := range t.Fields {
			row = append(row, rec.Values[f.Key])
		}
		rows = append(rows, row)
	}
	return rows
}

func catalogCSV(rows [][]string) []byte {
	var b strings.Builder
	b.WriteString("\uFEFF")
	for _, row := range rows {
		for i, cell := range row {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(csvCell(cell))
		}
		b.WriteString("\r\n")
	}
	return []byte(b.String())
}

// ExportCatalog writes the catalog for a template into a fresh folder
// under parent (format "csv" or "xlsx"); existing files are never
// overwritten because the folder is new.
func ExportCatalog(dir, templateID, format, parent string) (Result, error) {
	if format != "csv" && format != "xlsx" {
		return Result{}, errors.New("导出格式需为 CSV 或 Excel")
	}
	archiveMu.Lock()
	s, err := loadArchiveStore(dir)
	if err != nil {
		archiveMu.Unlock()
		return Result{}, err
	}
	t := s.template(templateID)
	if t == nil {
		archiveMu.Unlock()
		return Result{}, fmt.Errorf("模板不存在: %s", templateID)
	}
	var records []MetaRecord
	for _, r := range s.records {
		if r.TemplateID == t.ID {
			records = append(records, r)
		}
	}
	template := *t
	archiveMu.Unlock()
	sort.Slice(records, func(i, j int) bool { return records[i].FileName < records[j].FileName })
	rows := catalogRows(&template, records)
	var data []byte
	if format == "csv" {
		data = catalogCSV(rows)
	} else {
		data, err = writeXLSX([]xlsxSheet{{Name: "档案目录", Rows: rows}})
		if err != nil {
			return Result{}, err
		}
	}
	outDir, err := os.MkdirTemp(parent, "DocTrans-")
	if err != nil {
		return Result{}, err
	}
	path := filepath.Join(outDir, "档案目录."+format)
	if err := os.WriteFile(path, data, 0600); err != nil {
		os.RemoveAll(outDir)
		return Result{}, err
	}
	return Result{Dir: outDir, Done: len(records), Bytes: int64(len(data)),
		Message: fmt.Sprintf("已导出 %d 条著录到 %s", len(records), filepath.Base(path))}, nil
}

type ImportResult struct {
	Matched int // rows matched to a batch file or existing record
	Created int // rows that became new records
	Issues  []string
	Message string
}

// parseCatalogTable reads CSV (UTF-8 or GB18030, as Chinese Excel
// produces both) or XLSX into string rows.
func parseCatalogTable(name string, data []byte) ([][]string, error) {
	if strings.HasSuffix(strings.ToLower(name), ".csv") {
		text := data
		if !utf8.Valid(text) {
			decoded, err := io.ReadAll(transform.NewReader(bytes.NewReader(text),
				simplifiedchinese.GB18030.NewDecoder()))
			if err != nil {
				return nil, fmt.Errorf("CSV 编码无法识别：%w", err)
			}
			text = decoded
		}
		text = bytes.TrimPrefix(text, []byte("\xEF\xBB\xBF"))
		reader := csv.NewReader(bytes.NewReader(text))
		reader.FieldsPerRecord = -1
		reader.LazyQuotes = true
		rows, err := reader.ReadAll()
		if err != nil {
			return nil, fmt.Errorf("CSV 无法解析：%w", err)
		}
		return rows, nil
	}
	sheets, err := readXLSX(data)
	if err != nil {
		return nil, err
	}
	return sheets[0].Rows, nil
}

// ImportCatalog imports a catalog file. Matching: 文档ID first, then
// unique 档号 among existing records, then unique 文件名 among the
// current batch and existing records. Unmatched rows with a 文件名 or
// 档号 become new records; ambiguous rows are skipped. Every problem
// is reported with its row number.
func ImportCatalog(dir, templateID, importPath string, batch []File) (ImportResult, error) {
	data, err := os.ReadFile(importPath)
	if err != nil {
		return ImportResult{}, err
	}
	table, err := parseCatalogTable(filepath.Base(importPath), data)
	if err != nil {
		return ImportResult{}, err
	}
	if len(table) == 0 {
		return ImportResult{}, errors.New("导入文件为空")
	}
	archiveMu.Lock()
	defer archiveMu.Unlock()
	s, err := loadArchiveStore(dir)
	if err != nil {
		return ImportResult{}, err
	}
	t := s.template(templateID)
	if t == nil {
		return ImportResult{}, fmt.Errorf("模板不存在: %s", templateID)
	}
	header := table[0]
	colField := map[int]string{}
	fileNameCol, docIDCol := -1, -1
	for i, h := range header {
		h = strings.TrimSpace(h)
		switch h {
		case "文件名":
			fileNameCol = i
			continue
		case "文档ID", "docId":
			docIDCol = i
			continue
		}
		for _, f := range t.Fields {
			if h == f.Label || h == f.Key {
				colField[i] = f.Key
			}
		}
	}
	if len(colField) == 0 {
		return ImportResult{}, errors.New("导入文件列与模板字段不匹配，未识别到任何字段列（表头应为模板字段名）")
	}
	// Known documents: batch files (docId = path) and existing records.
	byFileName := map[string][]string{}
	for _, file := range batch {
		byFileName[filepath.Base(file.Path)] = append(byFileName[filepath.Base(file.Path)], file.Path)
	}
	for _, r := range s.records {
		if r.FileName != "" {
			known := false
			for _, id := range byFileName[r.FileName] {
				known = known || id == r.DocID
			}
			if !known {
				byFileName[r.FileName] = append(byFileName[r.FileName], r.DocID)
			}
		}
	}
	byDanghao := map[string][]string{}
	for _, r := range s.records {
		if dh := trimOrEmpty(r.Values["danghao"]); dh != "" {
			byDanghao[dh] = append(byDanghao[dh], r.DocID)
		}
	}
	result := ImportResult{Issues: []string{}}
	cell := func(row []string, col int) string {
		if col < 0 || col >= len(row) {
			return ""
		}
		return trimOrEmpty(row[col])
	}
	for r := 1; r < len(table); r++ {
		row := table[r]
		rowNo := r + 1
		values := map[string]string{}
		for col, key := range colField {
			if v := cell(row, col); v != "" {
				// Undo the export-time formula neutralization so a
				// round trip restores the original value.
				if strings.HasPrefix(v, "'") && len(v) > 1 &&
					strings.ContainsRune("=+-@", rune(v[1])) {
					v = v[1:]
				}
				values[key] = v
			}
		}
		if len(values) == 0 && cell(row, fileNameCol) == "" && cell(row, docIDCol) == "" {
			continue
		}
		// Per-row field validation, reported but not blocking import.
		for _, f := range t.Fields {
			if v := values[f.Key]; v != "" {
				if msg := checkMetaValue(f, v); msg != "" {
					result.Issues = append(result.Issues,
						fmt.Sprintf("第%d行 %s：%s", rowNo, f.Label, msg))
				}
			} else if f.Required {
				result.Issues = append(result.Issues,
					fmt.Sprintf("第%d行 %s：必填缺失", rowNo, f.Label))
			}
		}
		rowDocID, rowFileName := cell(row, docIDCol), cell(row, fileNameCol)
		danghao := values["danghao"]
		docID, ambiguous := "", ""
		switch {
		case rowDocID != "" && s.record(rowDocID) != nil:
			docID = rowDocID
		case rowDocID != "" && isBatchPath(batch, rowDocID):
			docID = rowDocID
		case danghao != "" && len(byDanghao[danghao]) == 1:
			docID = byDanghao[danghao][0]
		case danghao != "" && len(byDanghao[danghao]) > 1:
			ambiguous = fmt.Sprintf("档号 %s 已著录于 %d 个文档", danghao, len(byDanghao[danghao]))
		case rowFileName != "" && len(byFileName[rowFileName]) == 1:
			docID = byFileName[rowFileName][0]
		case rowFileName != "" && len(byFileName[rowFileName]) > 1:
			ambiguous = fmt.Sprintf("文件名 %s 对应 %d 个文档", rowFileName, len(byFileName[rowFileName]))
		}
		created := false
		if docID == "" {
			if ambiguous != "" {
				result.Issues = append(result.Issues,
					fmt.Sprintf("第%d行匹配歧义（%s），已跳过，请补文档ID列后重导", rowNo, ambiguous))
				continue
			}
			switch {
			case rowDocID != "":
				docID = rowDocID
			case rowFileName != "":
				docID = "file:" + rowFileName
			case danghao != "":
				docID = "danghao:" + danghao
			default:
				result.Issues = append(result.Issues,
					fmt.Sprintf("第%d行无文件名/档号/文档ID，无法著录，已跳过", rowNo))
				continue
			}
			created = s.record(docID) == nil
		}
		rec := s.record(docID)
		if rec == nil {
			s.records = append(s.records, MetaRecord{DocID: docID, Values: map[string]string{}})
			rec = &s.records[len(s.records)-1]
		}
		rec.TemplateID = t.ID
		if rowFileName != "" {
			rec.FileName = rowFileName
		} else if rec.FileName == "" && isBatchPath(batch, docID) {
			rec.FileName = filepath.Base(docID)
		}
		for k, v := range values {
			rec.Values[k] = v
		}
		rec.UpdatedAt = nowStamp()
		if danghao != "" {
			known := false
			for _, id := range byDanghao[danghao] {
				known = known || id == docID
			}
			if !known {
				byDanghao[danghao] = append(byDanghao[danghao], docID)
			}
		}
		if created {
			result.Created++
		} else {
			result.Matched++
		}
	}
	if err := s.saveRecords(); err != nil {
		return ImportResult{}, err
	}
	// Duplicate archive numbers after import are reported too.
	for _, issue := range s.validateRecords(t, nil) {
		if strings.HasPrefix(issue.Message, "档号重复") {
			result.Issues = append(result.Issues,
				fmt.Sprintf("%s（%s）：%s", issue.FileName, issue.DocID, issue.Message))
		}
	}
	result.Message = fmt.Sprintf("导入完成：匹配 %d 行、新建 %d 行、问题 %d 项",
		result.Matched, result.Created, len(result.Issues))
	return result, nil
}

func isBatchPath(batch []File, path string) bool {
	for _, f := range batch {
		if f.Path == path {
			return true
		}
	}
	return false
}

// ---- archive number rule & folder structure ----

// ArchiveSegment is one part of an archive number. Kind "fixed" uses
// Value verbatim; "seq" is the running number (Width zero-padded,
// starting at the rule's SeqStart). Sep is printed before the segment
// (empty for the first). The default rule mirrors the old format
// J001-WS·2016-Y-BGS-0005 （全宗号-门类·年度-保管期限-机构-件号）.
type ArchiveSegment struct {
	Name  string
	Kind  string // fixed / seq
	Value string
	Sep   string
	Width int // zero-pad width for seq (and numeric fixed values when >0)
}

type ArchiveRule struct {
	Segments  []ArchiveSegment
	SeqStart  int
	Folder    string // none / flat / parts / cumulative
	SeqInPath bool   // include the seq segment as its own folder level
}

func DefaultArchiveRule() ArchiveRule {
	return ArchiveRule{
		SeqStart: 1,
		Folder:   "parts",
		Segments: []ArchiveSegment{
			{Name: "全宗号", Kind: "fixed", Value: "J001"},
			{Name: "门类代码", Kind: "fixed", Value: "WS", Sep: "-"},
			{Name: "年度", Kind: "fixed", Value: fmt.Sprint(time.Now().Year()), Sep: "·"},
			{Name: "保管期限", Kind: "fixed", Value: "Y", Sep: "-"},
			{Name: "机构代码", Kind: "fixed", Value: "BGS", Sep: "-"},
			{Name: "件号", Kind: "seq", Sep: "-", Width: 4},
		},
	}
}

var illegalNameChars = `\/:*?"<>|`

func (r ArchiveRule) valid() error {
	if len(r.Segments) == 0 || len(r.Segments) > 12 {
		return errors.New("档号规则段数需在 1-12 之间")
	}
	seqs := 0
	for i, seg := range r.Segments {
		if strings.TrimSpace(seg.Name) == "" {
			return fmt.Errorf("第 %d 段名称不能为空", i+1)
		}
		switch seg.Kind {
		case "fixed":
			v := strings.TrimSpace(seg.Value)
			if v == "" {
				return fmt.Errorf("段「%s」的值不能为空", seg.Name)
			}
			if strings.ContainsAny(v, illegalNameChars) || v == "." || v == ".." {
				return fmt.Errorf("段「%s」的值含非法字符: %s", seg.Name, v)
			}
		case "seq":
			seqs++
			if seg.Width < 1 || seg.Width > 10 {
				return fmt.Errorf("段「%s」的流水号位数需在 1-10 之间", seg.Name)
			}
		default:
			return fmt.Errorf("段「%s」类型无效", seg.Name)
		}
		if strings.ContainsAny(seg.Sep, illegalNameChars) {
			return fmt.Errorf("段「%s」的分隔符含非法字符", seg.Name)
		}
		if seg.Width < 0 || seg.Width > 10 {
			return fmt.Errorf("段「%s」的补零位数无效", seg.Name)
		}
	}
	if seqs > 1 {
		return errors.New("档号规则只能有一段流水号")
	}
	if r.SeqStart < 0 {
		return errors.New("流水号起始值无效")
	}
	switch r.Folder {
	case "", "none", "flat", "parts", "cumulative":
	default:
		return errors.New("文件夹结构方式无效")
	}
	return nil
}

func (r ArchiveRule) segmentValue(seg ArchiveSegment, seq int) string {
	if seg.Kind == "seq" {
		return fmt.Sprintf("%0*d", seg.Width, seq)
	}
	v := strings.TrimSpace(seg.Value)
	if seg.Width > 0 {
		if n, err := strconv.Atoi(v); err == nil {
			return fmt.Sprintf("%0*d", seg.Width, n)
		}
	}
	return v
}

// number builds the archive number for the i-th item (0-based).
func (r ArchiveRule) number(i int) string {
	var b strings.Builder
	for _, seg := range r.Segments {
		b.WriteString(seg.Sep)
		b.WriteString(r.segmentValue(seg, r.SeqStart+i))
	}
	return b.String()
}

// folderPath is the relative directory for the i-th item under the
// chosen structure, mirroring the old folder rules 1 (parts: each
// segment a level, then the full number) and 2 (cumulative levels).
// "flat" is just the full number; "none" creates nothing.
func (r ArchiveRule) folderPath(i int) string {
	switch r.Folder {
	case "", "none":
		return ""
	case "flat":
		return r.number(i)
	}
	var levels []string
	if r.Folder == "parts" {
		for _, seg := range r.Segments {
			if seg.Kind == "seq" && !r.SeqInPath {
				continue
			}
			levels = append(levels, r.segmentValue(seg, r.SeqStart+i))
		}
		levels = append(levels, r.number(i))
	} else { // cumulative
		var b strings.Builder
		for _, seg := range r.Segments {
			if seg.Kind == "seq" && !r.SeqInPath {
				continue
			}
			b.WriteString(seg.Sep)
			b.WriteString(r.segmentValue(seg, r.SeqStart+i))
			levels = append(levels, b.String())
		}
		if !r.SeqInPath {
			levels = append(levels, r.number(i))
		}
	}
	return filepath.Join(levels...)
}

type ArchivePreview struct {
	Numbers []string
	Paths   []string // relative folder per number ("" when Folder=none)
}

func PreviewArchiveNumbers(rule ArchiveRule, count int) (ArchivePreview, error) {
	if err := rule.valid(); err != nil {
		return ArchivePreview{}, err
	}
	if count < 1 || count > 10000 {
		return ArchivePreview{}, errors.New("生成数量需在 1-10000 之间")
	}
	preview := ArchivePreview{}
	for i := 0; i < count; i++ {
		preview.Numbers = append(preview.Numbers, rule.number(i))
		preview.Paths = append(preview.Paths, rule.folderPath(i))
	}
	return preview, nil
}

// CreateArchiveFolders creates the folder structure under parent.
// Existing directories are kept as-is and counted, never overwritten
// or emptied; a file blocking a path is reported, not removed.
func CreateArchiveFolders(rule ArchiveRule, count int, parent string) (Result, error) {
	preview, err := PreviewArchiveNumbers(rule, count)
	if err != nil {
		return Result{}, err
	}
	if rule.Folder == "" || rule.Folder == "none" {
		return Result{}, errors.New("当前规则不创建文件夹，请先选择文件夹结构方式")
	}
	result := Result{Dir: parent}
	var failures []string
	for i, rel := range preview.Paths {
		target := filepath.Join(parent, rel)
		if info, err := os.Stat(target); err == nil {
			if info.IsDir() {
				result.Done++
				continue
			}
			result.Failed++
			if len(failures) < 5 {
				failures = append(failures, preview.Numbers[i]+"（同名文件已存在，未覆盖）")
			}
			continue
		}
		if err := os.MkdirAll(target, 0755); err != nil {
			result.Failed++
			if len(failures) < 5 {
				failures = append(failures, fmt.Sprintf("%s（%s）", preview.Numbers[i], err))
			}
			continue
		}
		result.Done++
	}
	if result.Done == 0 {
		return Result{}, fmt.Errorf("没有文件夹创建成功：%s", strings.Join(failures, "；"))
	}
	result.Pages = result.Done
	result.Message = fmt.Sprintf("已就绪 %d 个档号文件夹（%s … %s）",
		result.Done, preview.Numbers[0], preview.Numbers[len(preview.Numbers)-1])
	if result.Failed > 0 {
		result.Message += fmt.Sprintf("，失败 %d 个：%s", result.Failed, strings.Join(failures, "；"))
	}
	return result, nil
}
