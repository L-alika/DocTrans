package core

// Stage 10: legacy (Java/Electron) data & license migration.
//
// NOTE (stage 11 legacy-identifier cleanup): the ".pdfutil" /
// "pdfutil-desktop" path names below are NOT Go-edition branding;
// they are the old edition's on-disk locations and must stay so
// migration can find existing user data. Do not rename them.
//
// Known legacy locations (from electron-app/installer.nsh and
// docs/windows-packaging.md):
//
//	%USERPROFILE%\.pdfutil\license\license.dat   ECDSA code (V2)
//	%USERPROFILE%\.pdfutil\{data,upload,output,logs,storage}
//	<install dir>\data\{license,config,database,storage,...}
//	%APPDATA%\pdfutil-desktop\config, %APPDATA%\PDF-APP\config
//
// The Go edition keeps flat files in its data directory
// (license.dat, metadata-templates.json, doc-metadata.json,
// preferences.json, tasks.json, watch.json, fulltext-index.json).
// Migration copies what it recognizes, never overwrites existing Go
// data, never deletes or modifies the legacy copy, and reports every
// item. Unknown legacy config/storage trees are copied verbatim into
// legacy-config/ and legacy-storage/ so nothing is silently lost.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// MigrationEntry is one planned/performed copy in the report.
type MigrationEntry struct {
	Source string
	Dest   string
	Action string // copied|would-copy|skipped-exists|skipped-same|error
	Bytes  int64
	Note   string
}

// MigrationReport summarizes a migration run (or dry run).
type MigrationReport struct {
	SourceRoot string
	DryRun     bool
	Entries    []MigrationEntry
	Copied     int
	Skipped    int
	Errors     int
	Message    string
}

// LegacyCandidate is a detected legacy data root.
type LegacyCandidate struct {
	Path  string
	Found []string // human-readable items present
}

// migrationRule maps a legacy relative path to a Go data-dir name.
type migrationRule struct {
	legacyRel []string // candidate relative paths, first existing wins
	destRel   string
	note      string
	tree      bool // copy whole directory tree
}

var migrationRules = []migrationRule{
	{[]string{"license/license.dat", ".pdfutil/license/license.dat", "license.dat"},
		"license.dat", "授权码（V2 与旧版同格式，可直接校验）", false},
	{[]string{"metadata-templates.json", "config/metadata-templates.json", "database/metadata-templates.json"},
		"metadata-templates.json", "档案元数据模板", false},
	{[]string{"doc-metadata.json", "config/doc-metadata.json", "database/doc-metadata.json"},
		"doc-metadata.json", "批量著录记录", false},
	{[]string{"preferences.json", "config/preferences.json"},
		"preferences.json", "界面偏好", false},
	{[]string{"tasks.json", "database/tasks.json"},
		legacyTaskArchive, "旧版任务历史（只读）", false},
	{[]string{"watch.json", "database/watch.json"},
		"watch.json", "文件夹监控规则", false},
	{[]string{"fulltext-index.json", "database/fulltext-index.json"},
		"fulltext-index.json", "全文索引", false},
	{[]string{"config"}, "legacy-config", "旧版配置目录（原样保留备查）", true},
	{[]string{"storage"}, "legacy-storage", "旧版本地存储（原样保留备查）", true},
}

// LegacyCandidates probes the known legacy locations plus any extra
// roots from DOCTRANS_LEGACY_DATA_DIRS (';'-separated on Windows,
// ':' elsewhere). Only roots that actually contain recognizable
// items are returned.
func LegacyCandidates() []LegacyCandidate {
	var roots []string
	if extra := os.Getenv("DOCTRANS_LEGACY_DATA_DIRS"); extra != "" {
		sep := ":"
		if runtime.GOOS == "windows" {
			sep = ";"
		}
		roots = append(roots, strings.Split(extra, sep)...)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots,
			filepath.Join(home, ".pdfutil"),
			filepath.Join(home, ".pdfutil", "data"),
		)
	}
	if appData := os.Getenv("APPDATA"); appData != "" {
		roots = append(roots,
			filepath.Join(appData, "pdfutil-desktop"),
			filepath.Join(appData, "PDF-APP"),
			filepath.Join(appData, "pdfutil"),
		)
	}
	if runtime.GOOS == "windows" {
		// Old installer defaulted to a non-C drive; probe the
		// documented examples. Users can always pick a folder
		// manually in the UI, so misses here are not fatal.
		roots = append(roots,
			`D:\DocTrans\data`, `D:\Tools\DocTrans\data`,
			`E:\DocTrans\data`, `E:\Tools\DocTrans\data`,
		)
	}
	seen := map[string]bool{}
	var candidates []LegacyCandidate
	for _, root := range roots {
		root = filepath.Clean(strings.TrimSpace(root))
		if root == "." || seen[strings.ToLower(root)] {
			continue
		}
		seen[strings.ToLower(root)] = true
		if found := probeLegacyRoot(root); len(found) > 0 {
			candidates = append(candidates, LegacyCandidate{Path: root, Found: found})
		}
	}
	return candidates
}

func probeLegacyRoot(root string) []string {
	var found []string
	for _, rule := range migrationRules {
		for _, rel := range rule.legacyRel {
			p := filepath.Join(root, filepath.FromSlash(rel))
			if info, err := os.Stat(p); err == nil && info.IsDir() == rule.tree {
				found = append(found, rule.note)
				break
			}
		}
	}
	sort.Strings(found)
	return found
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyFileNoOverwrite copies src to dest only if dest does not
// exist; identical existing content is reported as skipped-same.
func copyFileNoOverwrite(src, dest string, dryRun bool) MigrationEntry {
	entry := MigrationEntry{Source: src, Dest: dest}
	info, err := os.Stat(src)
	if err != nil {
		entry.Action = "error"
		entry.Note = err.Error()
		return entry
	}
	entry.Bytes = info.Size()
	if _, err := os.Stat(dest); err == nil {
		srcHash, srcErr := fileHash(src)
		dstHash, dstErr := fileHash(dest)
		if srcErr == nil && dstErr == nil && srcHash == dstHash {
			entry.Action = "skipped-same"
			entry.Note = "新位置已有相同内容"
		} else {
			entry.Action = "skipped-exists"
			entry.Note = "新位置已有文件，未覆盖（请人工核对后决定）"
		}
		return entry
	}
	if dryRun {
		entry.Action = "would-copy"
		return entry
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		entry.Action = "error"
		entry.Note = err.Error()
		return entry
	}
	in, err := os.Open(src)
	if err != nil {
		entry.Action = "error"
		entry.Note = err.Error()
		return entry
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".migrate-*")
	if err != nil {
		entry.Action = "error"
		entry.Note = err.Error()
		return entry
	}
	tmpName := tmp.Name()
	_, copyErr := io.Copy(tmp, in)
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(tmpName)
		entry.Action = "error"
		if copyErr != nil {
			entry.Note = copyErr.Error()
		} else {
			entry.Note = closeErr.Error()
		}
		return entry
	}
	_ = os.Chmod(tmpName, 0600)
	if err := publishNew(tmpName, dest); err != nil {
		_ = os.Remove(tmpName)
		if errors.Is(err, os.ErrExist) {
			entry.Action = "skipped-exists"
			entry.Note = "目标已有文件，未覆盖"
		} else {
			entry.Action = "error"
			entry.Note = err.Error()
		}
		return entry
	}
	_ = os.Remove(tmpName)
	// Verify the copy byte-for-byte.
	srcHash, srcErr := fileHash(src)
	dstHash, dstErr := fileHash(dest)
	if srcErr != nil || dstErr != nil || srcHash != dstHash {
		entry.Action = "error"
		entry.Note = "复制后校验不一致，请重试"
		return entry
	}
	entry.Action = "copied"
	return entry
}

func copyTreeNoOverwrite(srcRoot, destRoot string, dryRun bool, report *MigrationReport) {
	_ = filepath.Walk(srcRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			report.Entries = append(report.Entries, MigrationEntry{
				Source: path, Action: "error", Note: err.Error()})
			return nil
		}
		if info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil // never follow symlinks out of the legacy tree
		}
		rel, relErr := filepath.Rel(srcRoot, path)
		if relErr != nil {
			return nil
		}
		report.Entries = append(report.Entries,
			copyFileNoOverwrite(path, filepath.Join(destRoot, rel), dryRun))
		return nil
	})
}

// MigrateLegacyData copies recognized legacy items from sourceRoot
// into the Go data directory. It never overwrites existing Go data
// and never modifies the legacy source. With dryRun it only reports
// the plan.
func MigrateLegacyData(sourceRoot, dataDir string, dryRun bool) (MigrationReport, error) {
	report := MigrationReport{SourceRoot: sourceRoot, DryRun: dryRun}
	info, err := os.Stat(sourceRoot)
	if err != nil {
		return report, fmt.Errorf("旧版数据目录不存在：%s", sourceRoot)
	}
	if !info.IsDir() {
		return report, errors.New("旧版数据路径不是文件夹")
	}
	absSrc, _ := filepath.Abs(sourceRoot)
	absDst, _ := filepath.Abs(dataDir)
	if dirWithin(absSrc, absDst) || dirWithin(absDst, absSrc) {
		return report, errors.New("旧版和新版数据目录不能相同或互相嵌套")
	}
	if !dryRun {
		preview, e := MigrateLegacyData(sourceRoot, dataDir, true)
		if e != nil {
			return report, e
		}
		if preview.Errors > 0 {
			preview.DryRun = false
			preview.Copied = 0
			preview.Message = "预检有错误，未写入任何文件。"
			return preview, nil
		}
	}
	for _, rule := range migrationRules {
		for _, rel := range rule.legacyRel {
			src := filepath.Join(sourceRoot, filepath.FromSlash(rel))
			srcInfo, err := os.Stat(src)
			if err != nil || srcInfo.IsDir() != rule.tree {
				continue
			}
			dest := filepath.Join(dataDir, filepath.FromSlash(rule.destRel))
			if rule.destRel == legacyTaskArchive {
				report.Entries = append(report.Entries, importTaskHistory(src, dest, dryRun))
			} else if rule.tree {
				before := len(report.Entries)
				copyTreeNoOverwrite(src, dest, dryRun, &report)
				for i := before; i < len(report.Entries); i++ {
					if report.Entries[i].Note == "" {
						report.Entries[i].Note = rule.note
					}
				}
			} else {
				entry := copyFileNoOverwrite(src, dest, dryRun)
				if entry.Note == "" {
					entry.Note = rule.note
				} else {
					entry.Note = rule.note + "；" + entry.Note
				}
				report.Entries = append(report.Entries, entry)
			}
			break // first existing candidate per rule only
		}
	}
	for _, e := range report.Entries {
		switch e.Action {
		case "copied", "would-copy":
			report.Copied++
		case "error":
			report.Errors++
		default:
			report.Skipped++
		}
	}
	switch {
	case len(report.Entries) == 0:
		report.Message = "该目录下没有可迁移的旧版数据（授权/模板/著录/配置）。请确认选择的是旧版 data 或 .pdfutil 目录。"
	case dryRun:
		report.Message = fmt.Sprintf("预览：将复制 %d 项，跳过 %d 项（新位置已有）。确认后点「开始迁移」。旧版数据不会被修改或删除。", report.Copied, report.Skipped)
	default:
		report.Message = fmt.Sprintf("迁移完成：复制 %d 项，跳过 %d 项，失败 %d 项。旧版数据原样保留；重启或重新打开本页可核对授权状态。", report.Copied, report.Skipped, report.Errors)
	}
	return report, nil
}
