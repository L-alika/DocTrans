package core

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Folder watching (stage 9), ported in spirit from the old Java
// FolderWatchService: rules and per-file records persist to watch.json
// in the user data directory and survive restarts. Polling scans (no
// OS notification dependency) look for new files; a file is submitted
// only after its size+mtime stayed identical for StableScans scans
// spanning at least (StableScans-1) intervals, so half-copied scans
// are not converted. Deduplication is by fingerprint: path+size+mtime,
// plus a SHA-256 check so an identical-size, identical-mtime replacement
// is not mistaken for the earlier revision. Failures retry a
// bounded number of times with backoff, then stop as failed-final
// until a human retries them. Disposition after success is keep, or
// archive a verified copy while keeping the original in the source folder.

type WatchRule struct {
	ID                string
	Name              string
	SourceDir         string
	OutputDir         string
	Spec              BatchSpec
	Extensions        []string // e.g. [".jpg", ".pdf"]; empty = default for the op
	IncludeSubdirs    bool
	Enabled           bool
	ScanIntervalSec   int
	StableScans       int
	MaxAttempts       int    // total tries per file version, default 3
	DispositionNotice string `json:",omitempty"`
	Disposition       string // keep | archive-copy (legacy move is normalized)
	ProcessedDir      string
	CreatedAt         string
	UpdatedAt         string
	LastScanAt        string
	LastError         string
}

func (r *WatchRule) withDefaults() {
	if r.ScanIntervalSec == 0 {
		r.ScanIntervalSec = 15
	}
	if r.StableScans == 0 {
		r.StableScans = 2
	}
	if r.MaxAttempts == 0 {
		r.MaxAttempts = 3
	}
	if r.Disposition == "move" {
		r.Disposition = "archive-copy"
		r.DispositionNotice = "旧规则「转换后移动」已调整为另存归档副本，原件不会移动或删除；请复核归档目录。"
	} // legacy rule: never remove an original
	if r.Disposition == "" {
		r.Disposition = "keep"
	}
	if r.Name == "" {
		r.Name = filepath.Base(r.SourceDir) + " → " + r.Spec.label()
	}
}

func defaultWatchExtensions(spec BatchSpec) []string {
	switch spec.Op {
	case "process":
		return []string{".jpg", ".jpeg", ".png", ".bmp", ".tif", ".tiff"}
	case "office":
		return []string{".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx",
			".odt", ".ods", ".odp", ".rtf"}
	default: // ocr, ofd, table
		return []string{".jpg", ".jpeg", ".png", ".bmp", ".tif", ".tiff", ".pdf"}
	}
}

func (r *WatchRule) extensions() map[string]bool {
	exts := r.Extensions
	if len(exts) == 0 {
		exts = defaultWatchExtensions(r.Spec)
	}
	out := map[string]bool{}
	for _, e := range exts {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" {
			continue
		}
		if !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		out[e] = true
	}
	return out
}

func dirWithin(child, parent string) bool {
	childAbs, err1 := filepath.Abs(child)
	parentAbs, err2 := filepath.Abs(parent)
	if err1 != nil || err2 != nil {
		return false
	}
	childAbs = strings.ToLower(filepath.Clean(childAbs))
	parentAbs = strings.ToLower(filepath.Clean(parentAbs))
	return childAbs == parentAbs ||
		strings.HasPrefix(childAbs, parentAbs+string(filepath.Separator))
}

func (r *WatchRule) valid() error {
	if err := r.Spec.valid(); err != nil {
		return err
	}
	if r.Spec.Op == "convert" {
		return errors.New("文件夹监控不支持整批 PDF 操作，请选择逐文件转换")
	}
	if r.SourceDir == "" || r.OutputDir == "" {
		return errors.New("请选择监控目录和输出目录")
	}
	if info, err := os.Stat(r.SourceDir); err != nil || !info.IsDir() {
		return errors.New("监控目录不存在：" + r.SourceDir)
	}
	if dirWithin(r.OutputDir, r.SourceDir) || dirWithin(r.SourceDir, r.OutputDir) {
		return errors.New("输出目录不能与监控目录相同或互相嵌套，否则会重复处理产物")
	}
	if r.Disposition != "keep" && r.Disposition != "archive-copy" {
		return errors.New("处理后请选择保留原件或另存归档副本")
	}
	if r.Disposition == "archive-copy" {
		if r.ProcessedDir == "" {
			return errors.New("选择归档副本时请指定归档目录")
		}
		if dirWithin(r.ProcessedDir, r.SourceDir) || dirWithin(r.ProcessedDir, r.OutputDir) {
			return errors.New("已处理目录不能位于监控目录或输出目录内")
		}
	}
	if r.ScanIntervalSec < 2 || r.ScanIntervalSec > 3600 {
		return errors.New("扫描间隔需在 2-3600 秒之间")
	}
	if r.StableScans < 1 || r.StableScans > 10 {
		return errors.New("稳定确认次数需在 1-10 之间")
	}
	if r.MaxAttempts < 1 || r.MaxAttempts > 10 {
		return errors.New("最大尝试次数需在 1-10 之间")
	}
	return nil
}

// WatchEntry is the deduplication/retry record for one source file.
type WatchEntry struct {
	SourceID      string
	OutputSHA256  string
	ArchiveStatus string `json:",omitempty"` // archived | needs-review
	RuleID        string
	Path          string
	Size          int64
	ModUnixNano   int64
	Hash          string
	Status        string // submitted | done | failed | failed-final
	Attempts      int
	TaskID        string
	OutputPath    string
	Error         string
	NextRetryAt   int64 // unix seconds
	UpdatedAt     string
}

type WatchHistory struct {
	RuleID   string
	RuleName string
	Path     string
	Status   string
	Message  string
	At       string
}

type WatchRuleView struct {
	Rule          WatchRule
	Submitted     int
	ArchiveIssues int
	Done          int
	Failed        int
}

type watchStore struct {
	Version int
	Rules   []*WatchRule
	Entries []*WatchEntry
	History []WatchHistory
}

type watchCandidate struct {
	size        int64
	modUnixNano int64
	scans       int
	firstSeen   time.Time
}

type WatchService struct {
	scanMu sync.Mutex
	dir    string
	center *TaskCenter

	mu         sync.Mutex
	rules      []*WatchRule
	entries    map[string]*WatchEntry // ruleID|lower(path)
	history    []WatchHistory
	candidates map[string]*watchCandidate
	lastScan   map[string]time.Time

	stop       chan struct{}
	exitFrozen bool // protected by mu; blocks new scans while preparing to exit
	wg         sync.WaitGroup
	now        func() time.Time
}

func NewWatchService(dir string, center *TaskCenter) (*WatchService, error) {
	w := &WatchService{
		dir: dir, center: center,
		entries:    map[string]*WatchEntry{},
		candidates: map[string]*watchCandidate{},
		lastScan:   map[string]time.Time{},
		now:        time.Now,
	}
	data, err := os.ReadFile(filepath.Join(dir, "watch.json"))
	if os.IsNotExist(err) {
		return w, nil
	}
	if err != nil {
		return nil, err
	}
	var store watchStore
	if err := json.Unmarshal(data, &store); err != nil {
		return nil, fmt.Errorf("watch.json 无法读取，请备份后检查：%w", err)
	}
	w.rules = store.Rules
	for _, r := range w.rules {
		if r != nil {
			r.withDefaults()
		}
	}
	w.history = store.History
	for _, e := range store.Entries {
		if e != nil {
			w.entries[watchKey(e.RuleID, e.Path)] = e
		}
	}
	return w, nil
}

func watchKey(ruleID, path string) string {
	return ruleID + "|" + strings.ToLower(filepath.Clean(path))
}

func (w *WatchService) stamp() string { return w.now().Format("2006-01-02 15:04:05") }

func (w *WatchService) persistLocked() error {
	if err := os.MkdirAll(w.dir, 0700); err != nil {
		return err
	}
	entries := make([]*WatchEntry, 0, len(w.entries))
	for _, e := range w.entries {
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].RuleID != entries[j].RuleID {
			return entries[i].RuleID < entries[j].RuleID
		}
		return entries[i].Path < entries[j].Path
	})
	f, err := os.CreateTemp(w.dir, "watch-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	store := watchStore{Version: 1, Rules: w.rules, Entries: entries, History: w.history}
	if err := json.NewEncoder(f).Encode(store); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(w.dir, "watch.json"))
}

func (w *WatchService) addHistoryLocked(rule *WatchRule, path, status, message string) {
	w.history = append(w.history, WatchHistory{
		RuleID: rule.ID, RuleName: rule.Name, Path: path,
		Status: status, Message: message, At: w.stamp(),
	})
	if len(w.history) > 200 {
		w.history = w.history[len(w.history)-200:]
	}
}

// Start begins polling enabled rules. Safe to call once.
func (w *WatchService) Start() {
	w.mu.Lock()
	if w.stop != nil || w.exitFrozen {
		w.mu.Unlock()
		return
	}
	w.stop = make(chan struct{})
	stop := w.stop
	w.wg.Add(1) // paired with the stop/freeze gate before releasing mu
	w.mu.Unlock()
	go func() {
		defer w.wg.Done()
		// Reconcile tasks that finished while the program was closed,
		// then scan everything once at startup.
		w.mu.Lock()
		ids := make([]string, 0, len(w.rules))
		for _, r := range w.rules {
			if r.Enabled {
				ids = append(ids, r.ID)
			}
		}
		w.mu.Unlock()
		for _, id := range ids {
			w.ScanNow(id)
		}
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				w.scanDue()
			}
		}
	}()
}

func (w *WatchService) Stop() {
	w.mu.Lock()
	if w.stop != nil {
		close(w.stop)
		w.stop = nil
	}
	w.mu.Unlock()
	w.wg.Wait()
}

func (w *WatchService) scanDue() {
	w.mu.Lock()
	var due []string
	now := w.now()
	for _, r := range w.rules {
		if !r.Enabled {
			continue
		}
		last, ok := w.lastScan[r.ID]
		if !ok || now.Sub(last) >= time.Duration(r.ScanIntervalSec)*time.Second {
			due = append(due, r.ID)
		}
	}
	w.mu.Unlock()
	for _, id := range due {
		w.ScanNow(id)
	}
}

// Rules returns rule views with per-status counts.
func (w *WatchService) Rules() []WatchRuleView {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]WatchRuleView, 0, len(w.rules))
	for _, r := range w.rules {
		view := WatchRuleView{Rule: *r}
		for _, e := range w.entries {
			if e.RuleID != r.ID {
				continue
			}
			if e.ArchiveStatus == "needs-review" {
				view.ArchiveIssues++
			}
			switch e.Status {
			case "submitted":
				view.Submitted++
			case "done":
				view.Done++
			case "failed", "failed-final":
				view.Failed++
			}
		}
		out = append(out, view)
	}
	return out
}

// SaveRule creates (empty ID) or updates a rule.
func (w *WatchService) SaveRule(in WatchRule) (WatchRule, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.exitFrozen {
		return WatchRule{}, errExitDraining
	}
	in.withDefaults()
	if err := in.valid(); err != nil {
		return WatchRule{}, err
	}
	if err := os.MkdirAll(in.OutputDir, 0700); err != nil {
		return WatchRule{}, err
	}
	if in.Disposition == "archive-copy" {
		if err := os.MkdirAll(in.ProcessedDir, 0700); err != nil {
			return WatchRule{}, err
		}
	}
	if in.ID == "" {
		var rnd [4]byte
		rand.Read(rnd[:])
		in.ID = "watch-" + hex.EncodeToString(rnd[:])
		in.CreatedAt = w.stamp()
		in.UpdatedAt = in.CreatedAt
		rule := in
		w.rules = append(w.rules, &rule)
		if err := w.persistLocked(); err != nil {
			return WatchRule{}, err
		}
		return rule, nil
	}
	for _, r := range w.rules {
		if r.ID == in.ID {
			in.CreatedAt = r.CreatedAt
			in.LastScanAt = r.LastScanAt
			in.UpdatedAt = w.stamp()
			*r = in
			if err := w.persistLocked(); err != nil {
				return WatchRule{}, err
			}
			return *r, nil
		}
	}
	return WatchRule{}, errors.New("监控规则不存在")
}

func (w *WatchService) DeleteRule(id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.exitFrozen {
		return errExitDraining
	}
	found := false
	for i, r := range w.rules {
		if r.ID == id {
			w.rules = slices.Delete(w.rules, i, i+1)
			found = true
			break
		}
	}
	if !found {
		return errors.New("监控规则不存在")
	}
	for key, e := range w.entries {
		if e.RuleID == id {
			delete(w.entries, key)
		}
	}
	for key := range w.candidates {
		if strings.HasPrefix(key, id+"|") {
			delete(w.candidates, key)
		}
	}
	delete(w.lastScan, id)
	return w.persistLocked()
}

func (w *WatchService) SetEnabled(id string, enabled bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.exitFrozen {
		return errExitDraining
	}
	for _, r := range w.rules {
		if r.ID == id {
			r.Enabled = enabled
			r.UpdatedAt = w.stamp()
			return w.persistLocked()
		}
	}
	return errors.New("监控规则不存在")
}

// RetryFailed resets failed entries of a rule so the next scan
// resubmits them (stability is re-confirmed quickly because the
// candidate is seeded as already stable).
func (w *WatchService) RetryFailed(id string) (int, error) {
	w.mu.Lock()
	if w.exitFrozen {
		w.mu.Unlock()
		return 0, errExitDraining
	}
	var rule *WatchRule
	for _, r := range w.rules {
		if r.ID == id {
			rule = r
		}
	}
	if rule == nil {
		w.mu.Unlock()
		return 0, errors.New("监控规则不存在")
	}
	count := 0
	for key, e := range w.entries {
		if e.RuleID == id && (e.Status == "failed" || e.Status == "failed-final") {
			e.Attempts = 0
			e.NextRetryAt = 0
			e.Status = "failed" // scan resubmits due failed entries
			e.Error = ""
			w.candidates[key] = &watchCandidate{
				size: e.Size, modUnixNano: e.ModUnixNano,
				scans: rule.StableScans, firstSeen: w.now().Add(-time.Hour),
			}
			count++
		}
	}
	err := w.persistLocked()
	w.mu.Unlock()
	if err != nil {
		return count, err
	}
	if count > 0 {
		w.ScanNow(id)
	}
	return count, nil
}

func (w *WatchService) History(ruleID string, limit int) []WatchHistory {
	w.mu.Lock()
	defer w.mu.Unlock()
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []WatchHistory
	for i := len(w.history) - 1; i >= 0 && len(out) < limit; i-- {
		if ruleID == "" || w.history[i].RuleID == ruleID {
			out = append(out, w.history[i])
		}
	}
	if out == nil {
		out = []WatchHistory{}
	}
	return out
}

// ScanNow reconciles submitted entries with their tasks, then scans
// the source directory once and submits newly stable files as one
// batch task. It returns how many files were submitted.
func (w *WatchService) ScanNow(id string) (int, error) {
	w.mu.Lock()
	frozen := w.exitFrozen
	w.mu.Unlock()
	if frozen {
		return 0, errExitDraining
	}
	w.scanMu.Lock()
	defer w.scanMu.Unlock()
	w.mu.Lock()
	if w.exitFrozen {
		w.mu.Unlock()
		return 0, errExitDraining
	}
	var rule *WatchRule
	for _, r := range w.rules {
		if r.ID == id {
			cp := *r
			rule = &cp
		}
	}
	if rule == nil {
		w.mu.Unlock()
		return 0, errors.New("监控规则不存在")
	}
	w.lastScan[id] = w.now()
	w.mu.Unlock()

	w.reconcile(rule)

	exts := rule.extensions()
	type found struct {
		path string
		info fs.FileInfo
	}
	var files []found
	scanErr := filepath.WalkDir(rule.SourceDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != rule.SourceDir && !rule.IncludeSubdirs {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !exts[strings.ToLower(filepath.Ext(path))] {
			return nil
		}
		if isTempName(d.Name()) {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 {
			return nil
		}
		files = append(files, found{path, info})
		return nil
	})

	now := w.now()
	var submit []File
	var submitKeys []string
	var stamps []int64
	w.mu.Lock()
	// Update the stored rule's scan bookkeeping.
	for _, r := range w.rules {
		if r.ID == id {
			r.LastScanAt = w.stamp()
			if scanErr != nil {
				r.LastError = scanErr.Error()
			} else {
				r.LastError = ""
			}
		}
	}
	seenKeys := map[string]bool{}
	for _, f := range files {
		key := watchKey(id, f.path)
		seenKeys[key] = true
		entry := w.entries[key]
		if entry != nil {
			sameVersion := entry.Size == f.info.Size() &&
				entry.ModUnixNano == f.info.ModTime().UnixNano()
			if sameVersion && entry.Status != "submitted" && entry.Hash != "" {
				digest, e := hashFile(f.path)
				if e != nil {
					continue
				}
				sameVersion = digest == entry.Hash
			}
			if !sameVersion && (entry.Status == "failed-final" || entry.Status == "failed") {
				entry.Status = "failed"
				entry.Attempts = 0
				entry.NextRetryAt = 0
			}
			switch {
			case entry.Status == "submitted":
				continue // in flight, whatever changed on disk
			case sameVersion && entry.Status == "done":
				continue // fingerprint dedupe
			case sameVersion && entry.Status == "failed-final":
				continue // bounded retries exhausted
			case sameVersion && entry.Status == "failed" &&
				entry.NextRetryAt > now.Unix():
				continue // backoff
			case !sameVersion && entry.Status == "done":
				// Changed on disk: a touch (same content) must not
				// reprocess; a real replacement must.
				if entry.Hash != "" {
					if hash, err := hashFile(f.path); err == nil && hash == entry.Hash {
						entry.Size = f.info.Size()
						entry.ModUnixNano = f.info.ModTime().UnixNano()
						entry.UpdatedAt = w.stamp()
						continue
					}
				}
				// New version: fresh attempt budget, re-confirm stability.
				entry.Status = "failed"
				entry.Attempts = 0
				entry.NextRetryAt = 0
				entry.Error = ""
				delete(w.candidates, key)
			}
		}
		// Stability / debounce.
		cand := w.candidates[key]
		if cand == nil || cand.size != f.info.Size() ||
			cand.modUnixNano != f.info.ModTime().UnixNano() {
			w.candidates[key] = &watchCandidate{
				size: f.info.Size(), modUnixNano: f.info.ModTime().UnixNano(),
				scans: 1, firstSeen: now,
			}
			cand = w.candidates[key]
		} else {
			cand.scans++
		}
		stableFor := time.Duration(rule.StableScans-1) *
			time.Duration(rule.ScanIntervalSec) * time.Second
		if cand.scans < rule.StableScans || now.Sub(cand.firstSeen) < stableFor {
			continue
		}
		submit = append(submit, File{
			Path: f.path, Kind: kinds[strings.ToLower(filepath.Ext(f.path))],
			Size: f.info.Size(),
		})
		submitKeys = append(submitKeys, key)
		stamps = append(stamps, f.info.ModTime().UnixNano())
	}
	// Forget candidates for vanished files.
	for key := range w.candidates {
		if strings.HasPrefix(key, id+"|") && !seenKeys[key] {
			delete(w.candidates, key)
		}
	}
	w.persistLocked()
	w.mu.Unlock()

	if len(submit) == 0 {
		return 0, nil
	}
	var filesReady []File
	var keysReady, hashes, ids []string
	var times []int64
	for i, file := range submit {
		p, h, sourceID, e := watchSnapshot(w.center.dir, file, stamps[i])
		if e != nil {
			w.mu.Lock()
			w.addHistoryLocked(rule, file.Path, "deferred", e.Error())
			_ = w.persistLocked()
			w.mu.Unlock()
			continue
		}
		file.snapshotPath = p
		filesReady = append(filesReady, file)
		keysReady = append(keysReady, submitKeys[i])
		hashes = append(hashes, h)
		ids = append(ids, sourceID)
		times = append(times, stamps[i])
	}
	if len(filesReady) == 0 {
		return 0, nil
	}
	submit, submitKeys = filesReady, keysReady
	task, err := w.center.Create(
		"监控："+rule.Name, rule.Spec, submit, rule.OutputDir, true, "watch:"+id)
	if err != nil {
		for _, f := range submit {
			releaseWatchSnapshot(w.center.dir, f.snapshotPath)
		}
		return 0, err
	}
	w.mu.Lock()
	for i, key := range submitKeys {
		f := submit[i]
		mod, hash := times[i], hashes[i]
		attempts := 1
		if old := w.entries[key]; old != nil && old.Status == "failed" {
			attempts = old.Attempts + 1
		}
		w.entries[key] = &WatchEntry{
			RuleID: id, Path: f.Path, Size: f.Size, ModUnixNano: mod,
			Hash: hash, SourceID: ids[i], Status: "submitted", Attempts: attempts,
			TaskID: task.ID, UpdatedAt: w.stamp(),
		}
		delete(w.candidates, key)
	}
	w.addHistoryLocked(rule, "", "submitted",
		fmt.Sprintf("提交 %d 个文件，任务 %s", len(submit), task.ID))
	w.persistLocked()
	w.mu.Unlock()
	if err := w.center.Start(task.ID); err != nil {
		return len(submit), err
	}
	return len(submit), nil
}

func isTempName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasPrefix(name, "~$") || strings.HasPrefix(name, ".") ||
		strings.HasSuffix(lower, ".tmp") || strings.HasSuffix(lower, ".part") ||
		strings.HasSuffix(lower, ".crdownload") || strings.HasSuffix(lower, ".download")
}

func hashFile(path string) (string, error) {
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

// reconcile folds finished task items back into watch entries:
// success marks done and applies disposition; failure schedules a
// bounded retry or stops as failed-final.
func (w *WatchService) reconcile(rule *WatchRule) {
	w.mu.Lock()
	var submitted []*WatchEntry
	for _, e := range w.entries {
		if e.RuleID == rule.ID && e.Status == "submitted" {
			cp := *e
			submitted = append(submitted, &cp)
		}
	}
	w.mu.Unlock()
	if len(submitted) == 0 {
		return
	}
	changed := false
	for _, entry := range submitted {
		task, ok := w.center.Get(entry.TaskID)
		var item *BatchItem
		if ok {
			for i := range task.Items {
				if strings.EqualFold(task.Items[i].Path, entry.Path) {
					item = &task.Items[i]
					break
				}
			}
		}
		w.mu.Lock()
		live := w.entries[watchKey(entry.RuleID, entry.Path)]
		if live == nil || live.Status != "submitted" || live.TaskID != entry.TaskID {
			w.mu.Unlock()
			continue
		}
		switch {
		case !ok || item == nil:
			live.Status = "failed-final"
			live.Error = "任务记录已被删除，不再自动重试（可在监控面板手动重试）"
			w.addHistoryLocked(rule, live.Path, "failed", live.Error)
			changed = true
		case item.Status == "done":
			live.Status = "done"
			live.OutputPath = item.OutputPath
			live.OutputSHA256 = item.OutputSHA256
			live.Error = ""
			live.NextRetryAt = 0
			w.addHistoryLocked(rule, live.Path, "done", "已转换："+item.OutputPath+"；源文件保留原处")
			changed = true
			if rule.Disposition == "archive-copy" {
				if err := w.archiveProcessedLocked(rule, live); err != nil {
					live.Error = err.Error()
					live.ArchiveStatus = "needs-review"
					w.addHistoryLocked(rule, live.Path, "disposition-failed", "副本未完成，请复核；"+err.Error())
				}
			}
			releaseWatchSnapshot(w.center.dir, item.WatchSnapshot)
		case item.Status == "failed":
			live.Error = item.Error
			if live.Attempts >= rule.MaxAttempts {
				live.Status = "failed-final"
				w.addHistoryLocked(rule, live.Path, "failed-final",
					fmt.Sprintf("已尝试 %d 次仍失败：%s", live.Attempts, item.Error))
			} else {
				live.Status = "failed"
				backoff := time.Duration(1<<live.Attempts) *
					time.Duration(rule.ScanIntervalSec) * time.Second
				if backoff > 10*time.Minute {
					backoff = 10 * time.Minute
				}
				live.NextRetryAt = w.now().Add(backoff).Unix()
				w.addHistoryLocked(rule, live.Path, "failed",
					fmt.Sprintf("第 %d 次失败，%s 后重试：%s",
						live.Attempts, backoff, item.Error))
			}
			changed = true
		case task.Status == "cancelled" && item.Status == "pending":
			// User cancelled the watch task: do not fight them with
			// automatic resubmission.
			live.Status = "failed-final"
			live.Error = "任务被手动取消，不再自动重试（可在监控面板手动重试）"
			w.addHistoryLocked(rule, live.Path, "failed", live.Error)
			changed = true
		}
		if changed {
			live.UpdatedAt = w.stamp()
		}
		w.mu.Unlock()
	}
	if changed {
		w.mu.Lock()
		w.persistLocked()
		w.mu.Unlock()
	}
}

// Preserve the source and the source-keyed dedupe record even when
// archiving to a different volume. The snapshot and product must match.
func (w *WatchService) archiveProcessedLocked(rule *WatchRule, entry *WatchEntry) error {
	dst, err := archiveVerified(rule, entry)
	if err != nil {
		return err
	}
	entry.ArchiveStatus = "archived"
	w.addHistoryLocked(rule, entry.Path, "archived", "归档副本已核对："+dst+"；原件仍在原处")
	return nil
}
