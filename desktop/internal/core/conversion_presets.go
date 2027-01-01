package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// ConversionPreset deliberately contains neither paths nor an executable task.
// Exactly one typed payload is accepted, for the current tool.
type ConversionPreset struct {
	Name   string         `json:"name"`
	Tool   string         `json:"tool"`
	Image  *ImageOptions  `json:"image,omitempty"`
	Ocr    *OcrOptions    `json:"ocr,omitempty"`
	Ofd    *OfdOptions    `json:"ofd,omitempty"`
	Office *OfficeOptions `json:"office,omitempty"`
	Table  *TableOptions  `json:"table,omitempty"`
	Qc     *QcOptions     `json:"qc,omitempty"`
}

type PresetShelf struct {
	Items    []ConversionPreset `json:"items"`
	State    string             `json:"state"` // ready, backup (read-only), damaged (read-only)
	Revision string             `json:"revision"`
}
type presetFile struct {
	Version int                `json:"version"`
	Items   []ConversionPreset `json:"items"`
}

const presetFilename = "conversion-presets.json"
const presetCap = 64
const presetByteLimit = 256 * 1024

var presetMu sync.Mutex // Desktop already enforces a single running Wails instance.

func presetName(s string) (string, error) {
	s = norm.NFC.String(strings.TrimSpace(s))
	if s == "" || utf8.RuneCountInString(s) > 48 || strings.ContainsAny(s, `/\:`) || strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		return "", errors.New("请填写 1 至 48 个字符的方案名称，不使用路径或控制字符")
	}
	return s, nil
}
func (p ConversionPreset) validate() error {
	count := 0
	for _, set := range []bool{p.Image != nil, p.Ocr != nil, p.Ofd != nil, p.Office != nil, p.Table != nil, p.Qc != nil} {
		if set {
			count++
		}
	}
	if count != 1 {
		return errors.New("方案只能包含当前工具的参数")
	}
	switch {
	case p.Tool == "process" && p.Image != nil:
		if p.Image.Quality == 0 || p.Image.Scale == 0 {
			return errors.New("请填写 JPG 质量和缩放比例")
		}
		if p.Image.DPI != 0 && (OcrOptions{DPI: p.Image.DPI}).valid() != nil {
			return errors.New("请选择界面支持的 DPI")
		}
		return p.Image.valid()
	case p.Tool == "ocr" && p.Ocr != nil:
		if p.Ocr.DPI == 0 {
			return errors.New("请选择扫描 DPI")
		}
		return p.Ocr.valid()
	case p.Tool == "ofd" && p.Ofd != nil:
		if p.Ofd.DPI == 0 {
			return errors.New("请选择扫描 DPI")
		}
		return p.Ofd.valid()
	case p.Tool == "office" && p.Office != nil:
		return p.Office.valid()
	case p.Tool == "table" && p.Table != nil:
		return (BatchSpec{Op: "table", Table: *p.Table}).valid()
	case p.Tool == "qc" && p.Qc != nil:
		return p.Qc.valid()
	default:
		return errors.New("方案与工具不匹配")
	}
}
func readPresetBytes(path string) ([]byte, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, errors.New("方案文件不是常规文件；未作修改")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, false, errors.New("方案文件正在变更；请刷新后重试")
	}
	data, err := io.ReadAll(io.LimitReader(f, presetByteLimit+1))
	if err != nil {
		return nil, false, err
	}
	if len(data) > presetByteLimit {
		return nil, false, errors.New("方案文件过大；未作修改，请备份后检查")
	}
	return data, true, nil
}

var futurePresets = errors.New("此方案文件来自更新的版本；为保留内容，当前版本不会改写")

func decodePresetFile(data []byte) ([]ConversionPreset, error) {
	var header struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return nil, err
	}
	if header.Version != 1 {
		if header.Version > 1 {
			return nil, futurePresets
		}
		return nil, errors.New("方案文件版本无效")
	}
	var d presetFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return nil, err
	}
	if d.Items == nil || len(d.Items) > presetCap {
		return nil, errors.New("方案数量无效")
	}
	for i, p := range d.Items {
		name, err := presetName(p.Name)
		if err != nil || name != p.Name {
			return nil, errors.New("方案名无效")
		}
		if err = p.validate(); err != nil {
			return nil, err
		}
		for _, older := range d.Items[:i] {
			if strings.EqualFold(p.Name, older.Name) {
				return nil, errors.New("方案名重复")
			}
		}
	}
	return d.Items, nil
}
func presetToken(state string, parts ...[]byte) string {
	h := sha256.New()
	fmt.Fprint(h, state)
	for _, part := range parts {
		sum := sha256.Sum256(part)
		h.Write(sum[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

type loadedShelf struct {
	PresetShelf
	original     []byte
	exists       bool
	brokenBackup []byte
	backupExists bool
}

func readShelf(dir string) (loadedShelf, error) {
	path := filepath.Join(dir, presetFilename)
	data, exists, err := readPresetBytes(path)
	s := loadedShelf{PresetShelf: PresetShelf{Items: []ConversionPreset{}, State: "ready"}, original: data, exists: exists}
	if err != nil {
		return s, err
	}
	if exists {
		items, e := decodePresetFile(data)
		if e == nil {
			s.Items = items
			s.Revision = presetToken("primary", data)
			return s, nil
		}
		if errors.Is(e, futurePresets) {
			return s, e
		}
	}
	backup, found, e := readPresetBytes(path + ".bak")
	if e != nil {
		return s, e
	}
	if !exists && !found {
		s.Revision = "empty"
		return s, nil
	}
	s.State = "damaged"
	if found {
		items, e := decodePresetFile(backup)
		if errors.Is(e, futurePresets) {
			return s, e
		}
		if e == nil {
			s.State = "backup"
			s.Items = items
		} else {
			s.brokenBackup = backup
			s.backupExists = true
		}
	}
	s.Revision = presetToken(fmt.Sprintf("%s:%t:%t", s.State, exists, found), data, backup)
	return s, nil
}
func ConversionPresets(dir string) (PresetShelf, error) {
	presetMu.Lock()
	defer presetMu.Unlock()
	s, e := readShelf(dir)
	return s.PresetShelf, e
}
func replacePresetFile(path string, data []byte) error {
	tmp, err := stageProduct(filepath.Dir(path), bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return os.Rename(tmp, path)
}

func retainUnreadable(dir string, data []byte) error {
	f, err := os.CreateTemp(dir, "conversion-presets-unreadable-*.json")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		os.Remove(f.Name())
		return errors.Join(err, closeErr)
	}
	return nil
}

// A mutation must name the revision actually shown; normal edits cannot
// silently overwrite a corrupt or future catalog, and creating never replaces.
func ChangeConversionPreset(dir, action, expected string, p ConversionPreset) (PresetShelf, error) {
	presetMu.Lock()
	defer presetMu.Unlock()
	fail := func(e error) (PresetShelf, error) { return PresetShelf{}, e }
	s, e := readShelf(dir)
	if e != nil {
		return fail(e)
	}
	if expected == "" || expected != s.Revision {
		return fail(errors.New("方案已变更，请刷新列表后重试"))
	}
	path := filepath.Join(dir, presetFilename)
	if action == "recover" {
		if s.State == "ready" {
			return fail(errors.New("当前方案无须恢复"))
		}
		// Keep exact copies, including an unreadable previous snapshot, before
		// allowing a user-requested reset. Never rotate a good fallback here.
		if s.exists {
			if e = retainUnreadable(dir, s.original); e != nil {
				return fail(e)
			}
		}
		if s.backupExists {
			if e = retainUnreadable(dir, s.brokenBackup); e != nil {
				return fail(e)
			}
		}
	} else {
		if s.State != "ready" {
			return fail(errors.New("方案文件需要恢复；未写入任何修改"))
		}
		name, e := presetName(p.Name)
		if e != nil {
			return fail(e)
		}
		p.Name = name
		idx := -1
		for i, item := range s.Items {
			if strings.EqualFold(name, item.Name) {
				idx = i
				break
			}
		}
		switch action {
		case "create":
			if idx >= 0 {
				return fail(errors.New("已有同名方案；请换个名称，或明确替换原方案"))
			}
			if len(s.Items) >= presetCap {
				return fail(fmt.Errorf("最多保存 %d 个方案，请先移除不需要的方案", presetCap))
			}
			if e = p.validate(); e != nil {
				return fail(e)
			}
			s.Items = append(s.Items, p)
		case "replace":
			if idx < 0 {
				return fail(errors.New("原方案不存在"))
			}
			if e = p.validate(); e != nil {
				return fail(e)
			}
			p.Name = s.Items[idx].Name
			s.Items[idx] = p
		case "remove":
			if idx < 0 {
				return fail(errors.New("原方案不存在"))
			}
			s.Items = append(s.Items[:idx], s.Items[idx+1:]...)
		default:
			return fail(errors.New("未知方案操作"))
		}
	}
	d, e := json.MarshalIndent(presetFile{Version: 1, Items: s.Items}, "", "  ")
	if e != nil {
		return fail(e)
	}
	if s.State == "ready" {
		backup := s.original
		if !s.exists {
			backup = d
		} // The sole first preset can be recovered too.
		if e = replacePresetFile(path+".bak", backup); e != nil {
			return fail(e)
		}
	}
	if e = replacePresetFile(path, d); e != nil {
		if s.State == "ready" && !s.exists {
			_ = os.Remove(path + ".bak")
		}
		return fail(e)
	}
	s.State = "ready"
	s.Revision = presetToken("primary", d)
	return s.PresetShelf, nil
}
