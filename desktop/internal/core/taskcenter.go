package core

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/api"
)

// Task center (stage 9): the main batch conversions run as persistent
// tasks instead of one-shot calls. A task record (spec, output folder,
// per-file status) is written to tasks.json in the user data directory
// on every file transition, so killing the program mid-batch loses at
// most the file in flight: on the next start a running task comes back
// paused and can be continued, skipping files already done (whose
// output still exists), retrying failures per file or per batch.
//
// Task status: queued / running / paused / done / failed / cancelled.
// "failed" means the run finished with at least one failed file (the
// successes are kept); "done" means every file succeeded. Item status:
// pending / running / done / failed. Cancelling keeps finished outputs
// and leaves the rest pending, unlike the old one-shot tools which
// removed the whole result folder; a cancelled task can be continued.
//
// Batches run one at a time (the OCR engine and LibreOffice profile
// are shared resources); further tasks wait as queued.

type BatchSpec struct {
	Op        string // process | ocr | ofd | office | table | convert
	ConvertOp string // images | merge | split | optimize, when Op == "convert"
	Image     ImageOptions
	Ocr       OcrOptions
	Ofd       OfdOptions
	Office    OfficeOptions
	Table     TableOptions
}

func (s BatchSpec) valid() error {
	switch s.Op {
	case "process":
		return s.Image.valid()
	case "ocr":
		return s.Ocr.valid()
	case "ofd":
		return s.Ofd.valid()
	case "office":
		return s.Office.valid()
	case "table":
		if s.Table.Format != "xlsx" && s.Table.Format != "csv" {
			return errors.New("表格导出格式需为 Excel 或 CSV")
		}
		return nil
	case "convert":
		switch s.ConvertOp {
		case "images", "merge", "split", "optimize":
			return nil
		}
		return errors.New("未知 PDF 操作")
	}
	return errors.New("未知任务类型")
}

func (s BatchSpec) label() string {
	switch s.Op {
	case "process":
		return "图片处理"
	case "ocr":
		return "OCR 双层 PDF"
	case "ofd":
		if s.Ofd.Mode == "double" {
			return "双层 OFD"
		}
		return "单层 OFD"
	case "office":
		return "Office 转换"
	case "table":
		return "表格识别"
	case "convert":
		return map[string]string{
			"images": "图片转 PDF", "merge": "合并 PDF",
			"split": "拆分 PDF", "optimize": "压缩 PDF",
		}[s.ConvertOp]
	}
	return s.Op
}

func (s BatchSpec) needsOcr() bool {
	return s.Op == "ocr" || s.Op == "table" ||
		(s.Op == "ofd" && s.Ofd.Mode == "double") ||
		(s.Op == "office" && s.Office.Output == "ofd-double")
}

// outputExt is the product extension for one input, "" for whole-batch
// convert tasks whose product naming Convert decides.
func (s BatchSpec) outputExt(srcPath string) string {
	switch s.Op {
	case "process":
		format := s.Image.Format
		if format == "keep" {
			switch strings.ToLower(filepath.Ext(srcPath)) {
			case ".jpg", ".jpeg":
				format = "jpeg"
			case ".tif", ".tiff":
				format = "tiff"
			default: // png, bmp (bmp is written as png), anything else
				format = "png"
			}
		}
		if format == "jpeg" {
			return ".jpg"
		}
		return "." + format
	case "ocr":
		return ".pdf"
	case "ofd":
		return ".ofd"
	case "office":
		if s.Office.Output == "pdf" {
			return ".pdf"
		}
		return ".ofd"
	case "table":
		return "." + s.Table.Format
	}
	return ""
}

type BatchItem struct {
	// SHA-256 of the published product. A legacy record lacking this proof cannot move a source.
	OutputSHA256  string
	WatchSnapshot string
	Path          string
	Name          string
	Kind          string
	Size          int64
	Status        string // pending | running | done | failed
	Error         string
	OutputName    string
	OutputPath    string
	Attempts      int
	Pages         int
	Bytes         int64
	StartedAt     string
	FinishedAt    string
	Preview       []TableSheet // table tasks only, capped
}

type BatchTask struct {
	ID        string
	Name      string
	Status    string // queued | running | paused | done | failed | cancelled
	Message   string
	Source    string // "manual" or "watch:<ruleID>"
	OutputDir string
	Spec      BatchSpec
	Items     []BatchItem
	// Whole-batch artifacts are stored once, never inferred from a historical directory.
	Products     []BatchProduct `json:",omitempty"`
	WholeOutcome string         `json:",omitempty"` // produced | no-gain | failed; empty = older/unverified
	CreatedAt    string
	UpdatedAt    string
	// Counts are computed on every snapshot, not persisted meaningfully.
	Done    int
	Failed  int
	Pending int
	Running int

	// WorkerActive is a read-only response field populated from the controller
	// under c.mu. A paused worker may still own the engine with zero running
	// files. Runtime ownership is never trusted from disk or stored on live tasks.
	WorkerActive *bool `json:",omitempty"`
	// Closing can remain frozen after every worker has stopped (e.g. an
	// index flush). Expose that independently on the same read-only snapshot.
	ActionsFrozen *bool `json:",omitempty"`
}

func (t *BatchTask) recount() {
	t.Done, t.Failed, t.Pending, t.Running = 0, 0, 0, 0
	for _, it := range t.Items {
		switch it.Status {
		case "done":
			t.Done++
		case "failed":
			t.Failed++
		case "running":
			t.Running++
		default:
			t.Pending++
		}
	}
}

type batchControl struct {
	started          bool // a runner goroutine owns this task (maybe queued)
	paused           bool
	cancelled        bool
	onlyIndex        int  // -1 = whole batch
	exitAfterCurrent bool // safe application exit: finish only a file already running
}

type convertOutcome struct {
	data    []byte
	pages   int
	preview []TableSheet
}

type TaskCenter struct {
	dir                       string
	storeFile                 string
	history, misplacedHistory []*BatchTask

	mu         sync.Mutex
	tasks      []*BatchTask
	controls   map[string]*batchControl
	seq        int
	exitFrozen bool // no new task ownership during exit preparation (mu protected)

	execMu sync.Mutex // one batch at a time
	wg     sync.WaitGroup

	lastPersist time.Time

	// Injectable for tests; nil means the real implementations.
	engineFactory func() (OcrEngine, error)
	convertOne    func(spec BatchSpec, file File, workDir string, engine OcrEngine,
		step func(string), cancelled func() bool) (convertOutcome, error)
	onUpdate   func(BatchTask)
	onItemDone func(outputPath string)
	now        func() time.Time
}

type taskStore struct {
	Version int
	Seq     int
	Tasks   []*BatchTask
}

const maxKeptTasks = 100

// NewTaskCenter loads tasks.json from dir (the user data directory).
// A task that was running when the program last exited comes back
// paused with its in-flight file reset to pending.
func NewTaskCenter(dir string) (*TaskCenter, error) {
	c := &TaskCenter{
		dir: dir, storeFile: "tasks.json", controls: map[string]*batchControl{},
		engineFactory: StartOcrEngine, now: time.Now,
	}
	// Optional archived history can never prevent the live task queue starting.
	if e := c.ReloadLegacyHistory(); e != nil {
		c.history = []*BatchTask{{ID: "legacy:unreadable", Name: "旧版任务记录", Status: "archived", Source: legacyTaskSource, Message: "只读历史无法读取，当前任务不受影响：" + e.Error()}}
	}
	data, err := os.ReadFile(filepath.Join(dir, c.storeFile))
	if err == nil && bytes.HasPrefix(bytes.TrimSpace(data), []byte("[")) {
		// Recover earlier builds which copied a Java array to tasks.json.
		// Preserve those bytes in place. New tasks use a separate file.
		rows, e := parseLegacyHistory(data)
		if e != nil {
			return nil, e
		}
		c.misplacedHistory = rows
		c.storeFile = "tasks-v1.json"
		data, err = os.ReadFile(filepath.Join(dir, c.storeFile))
	}
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	var store taskStore
	if err := json.Unmarshal(data, &store); err != nil {
		return nil, fmt.Errorf("tasks.json 无法读取，请备份后检查：%w", err)
	}
	c.seq = store.Seq
	changed := false
	for _, t := range store.Tasks {
		if t == nil || t.ID == "" {
			continue
		}
		// An old or externally edited snapshot cannot restore process ownership.
		if t.WorkerActive != nil || t.ActionsFrozen != nil {
			t.WorkerActive = nil
			t.ActionsFrozen = nil
			changed = true
		}
		for i := range t.Items {
			if t.Items[i].Status == "running" {
				t.Items[i].Status = "pending"
				changed = true
			}
		}
		if t.Status == "running" {
			t.Status = "paused"
			t.Message = "程序上次退出时任务未完成，已暂停，可继续（已完成文件会跳过）"
			changed = true
		}
		t.recount()
		c.tasks = append(c.tasks, t)
		c.controls[t.ID] = &batchControl{onlyIndex: -1}
	}
	if changed {
		c.mu.Lock()
		err = c.persistLocked()
		c.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	return c, nil
}

// SetHooks wires UI notifications and the full-text auto-index hook.
// onUpdate receives a snapshot after every persisted transition and
// progress step; onItemDone receives each finished product path.
func (c *TaskCenter) SetHooks(onUpdate func(BatchTask), onItemDone func(string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onUpdate, c.onItemDone = onUpdate, onItemDone
}

func (c *TaskCenter) persistLocked() error {
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(c.dir, "tasks-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	if err := enc.Encode(taskStore{Version: 1, Seq: c.seq, Tasks: c.tasks}); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	// This same-directory rename is the snapshot commit point. Every
	// returned error precedes or is the failed replacement itself; nothing
	// fallible that can turn a completed replacement into an error follows.
	// The data directory is local and exclusively leased by the desktop.
	if err := os.Rename(f.Name(), filepath.Join(c.dir, c.storeFile)); err != nil {
		return err
	}
	c.lastPersist = time.Now()
	return nil
}

// failedTaskChange differentiates a rejected explicit user operation from a
// processing failure. A failed pause/cancel has not stopped an active worker.
func failedTaskChange(err error) error {
	return fmt.Errorf("任务记录保存失败，本次操作未生效；请检查数据目录后重试（运行中的任务仍按原状态处理）：%w", err)
}

type taskChange struct {
	task    BatchTask
	control batchControl
}

func captureTaskChange(t *BatchTask, ctl *batchControl) taskChange {
	// Only commands that edit item fields need to detach the item slice.
	// Products and nested previews are read-only in these commands. Capture
	// the original slice identity, so a rollback needs no additional copy.
	return taskChange{task: *t, control: *ctl}
}

// Commit explicit task commands while c.mu is still held. The worker cannot
// observe a tentative control or progress change. Only restore the task and
// owner changed by this command, not the independently committed queue.
func (c *TaskCenter) saveTaskChangeLocked(t *BatchTask, ctl *batchControl, previous taskChange) error {
	if err := c.persistLocked(); err != nil {
		*t = previous.task
		*ctl = previous.control
		return failedTaskChange(err)
	}
	return nil
}

// maybePersistLocked coalesces per-file transition writes: a huge
// batch would otherwise rewrite tasks.json for every file. Losing the
// last fraction of a second of item states in a crash is safe - those
// files are simply redone on resume (products are written atomically).
// Status transitions, pause/cancel and finish always persist at once.
func (c *TaskCenter) maybePersistLocked() {
	if time.Since(c.lastPersist) < 500*time.Millisecond {
		return
	}
	c.persistLocked()
}

func (c *TaskCenter) stamp() string { return c.now().Format("2006-01-02 15:04:05") }

func snapshotTask(t *BatchTask) BatchTask {
	v := *t
	v.WorkerActive = nil
	v.ActionsFrozen = nil
	v.Items = slices.Clone(t.Items)
	v.Products = slices.Clone(t.Products)
	v.recount()
	return v
}

// taskViewLocked attaches the current ownership to a copy, never to the
// persisted task. Call only while c.mu is held.
func (c *TaskCenter) taskViewLocked(t *BatchTask) BatchTask {
	v := snapshotTask(t)
	ctl := c.controls[t.ID]
	active := t.Status != "archived" && ctl != nil && ctl.started
	v.WorkerActive = &active
	frozen := c.exitFrozen
	v.ActionsFrozen = &frozen
	return v
}

func (c *TaskCenter) notify(t *BatchTask) {
	c.mu.Lock()
	fn := c.onUpdate
	v := c.taskViewLocked(t)
	c.mu.Unlock()
	if fn != nil {
		fn(v)
	}
}

// Create records a new queued task. With exactOutput the products go
// directly into outputParent (folder-watch archiving); otherwise a
// fresh DocTrans-* folder is created under it, like the one-shot tools.
// Product names are fixed here (deduplicated within the batch and, for
// exact output, against files already in the folder) so resuming a
// task never renames or duplicates earlier products.
func (c *TaskCenter) Create(name string, spec BatchSpec, files []File,
	outputParent string, exactOutput bool, source string) (BatchTask, error) {
	// Serialize record creation (including output folder creation) with the exit gate.
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.exitFrozen {
		return BatchTask{}, errExitDraining
	}
	// Stage 10 licensing gate: covers manual batches and folder
	// watching alike. Existing tasks/data remain readable and
	// resumable records are not deleted; only new work is gated.
	if err := RequireFeature(c.dir, featureForOp(spec.Op)); err != nil {
		return BatchTask{}, err
	}
	if err := spec.valid(); err != nil {
		return BatchTask{}, err
	}
	if len(files) == 0 {
		return BatchTask{}, errors.New("没有要处理的文件")
	}
	if outputParent == "" {
		return BatchTask{}, errors.New("没有选择输出位置")
	}
	outDir := outputParent
	used := map[string]bool{}
	if exactOutput {
		if err := os.MkdirAll(outDir, 0700); err != nil {
			return BatchTask{}, err
		}
		if entries, err := os.ReadDir(outDir); err == nil {
			for _, e := range entries {
				used[strings.ToLower(e.Name())] = true
			}
		}
	} else {
		dir, err := os.MkdirTemp(outputParent, "DocTrans-")
		if err != nil {
			return BatchTask{}, err
		}
		outDir = dir
	}
	if name == "" {
		name = spec.label()
	}
	if source == "" {
		source = "manual"
	}
	if exactOutput {
		// Avoid colliding with products of earlier tasks writing to
		// the same folder (e.g. two watch batches still in flight).
		for _, other := range c.tasks {
			if !strings.EqualFold(other.OutputDir, outDir) {
				continue
			}
			active := other.Status == "queued" || other.Status == "running" ||
				other.Status == "paused"
			for _, item := range other.Items {
				// Reserve names already produced or still in flight;
				// a failed task's unused name may be reused.
				if item.OutputName != "" && (active || item.Status == "done") {
					used[strings.ToLower(item.OutputName)] = true
				}
			}
		}
	}
	// Pruning can remove old completed records as part of a create. Work on
	// detached collection storage until the new snapshot is saved, otherwise a
	// later unrelated write can make a failed create/prune durable.
	previousTasks, previousControls, previousSeq := c.tasks, c.controls, c.seq
	c.tasks = slices.Clone(c.tasks)
	c.controls = maps.Clone(c.controls)
	c.seq++
	var rnd [3]byte
	rand.Read(rnd[:])
	t := &BatchTask{
		ID:   fmt.Sprintf("%s-%03d-%s", c.now().Format("20060102-150405"), c.seq, hex.EncodeToString(rnd[:])),
		Name: name, Status: "queued", Source: source,
		OutputDir: outDir, Spec: spec,
		CreatedAt: c.stamp(), UpdatedAt: c.stamp(),
	}
	for _, f := range files {
		item := BatchItem{
			Path: f.Path, Name: filepath.Base(f.Path), Kind: f.Kind,
			Size: f.Size, Status: "pending", WatchSnapshot: f.snapshotPath,
		}
		if ext := spec.outputExt(f.Path); ext != "" {
			item.OutputName = uniqueName(used, item.Name, ext, "output")
		}
		t.Items = append(t.Items, item)
	}
	c.tasks = append(c.tasks, t)
	c.controls[t.ID] = &batchControl{onlyIndex: -1}
	c.pruneLocked()
	if err := c.persistLocked(); err != nil {
		c.tasks, c.controls, c.seq = previousTasks, previousControls, previousSeq
		// An attempted create may have allocated an empty output directory.
		// Never delete from a chosen path or a replaced directory on failure.
		return BatchTask{}, failedTaskChange(err)
	}
	return c.taskViewLocked(t), nil
}

// pruneLocked drops the oldest finished records beyond the cap.
// Products on disk are never deleted.
func (c *TaskCenter) pruneLocked() {
	for len(c.tasks) > maxKeptTasks {
		idx := -1
		for i, t := range c.tasks {
			if !c.controls[t.ID].started &&
				(t.Status == "done" || t.Status == "cancelled" || t.Status == "failed") {
				idx = i
				break
			}
		}
		if idx < 0 {
			return
		}
		delete(c.controls, c.tasks[idx].ID)
		c.tasks = slices.Delete(c.tasks, idx, idx+1)
	}
}

// List returns task snapshots, newest first.
func (c *TaskCenter) List() []BatchTask {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]BatchTask, 0, len(c.tasks))
	for i := len(c.tasks) - 1; i >= 0; i-- {
		out = append(out, c.taskViewLocked(c.tasks[i]))
	}
	seen := map[string]bool{}
	for _, set := range [][]*BatchTask{c.history, c.misplacedHistory} {
		for i := len(set) - 1; i >= 0; i-- {
			t := set[i]
			if !seen[t.ID] {
				out = append(out, c.taskViewLocked(t))
				seen[t.ID] = true
			}
		}
	}
	return out
}

func (c *TaskCenter) Get(id string) (BatchTask, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t := c.findLocked(id); t != nil {
		return c.taskViewLocked(t), true
	}
	if t := c.historyByID(id); t != nil {
		return c.taskViewLocked(t), true
	}
	return BatchTask{}, false
}

func (c *TaskCenter) findLocked(id string) *BatchTask {
	for _, t := range c.tasks {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// Control applies pause / resume / retry / cancel / delete.
//   - pause: a started task stops between files (the file in flight
//     finishes); resume clears the pause, or relaunches a task that
//     is not started (queued/paused/cancelled/failed). Continuing a
//     task whose only remaining files failed retries those files.
//   - retry: failed files go back to pending and the task relaunches.
//   - cancel: finished outputs stay, the rest stays pending and can
//     be continued later.
//   - delete: removes the record only, never the products.
func (c *TaskCenter) Control(id, action string) error {
	c.mu.Lock()
	if c.exitFrozen {
		c.mu.Unlock()
		return errExitDraining
	}
	if c.historyByID(id) != nil {
		c.mu.Unlock()
		return errors.New("旧版记录只读，不能执行或删除；如需转换，请新建任务")
	}
	t := c.findLocked(id)
	if t == nil {
		c.mu.Unlock()
		return errors.New("任务不存在")
	}
	ctl := c.controls[id]
	previous := captureTaskChange(t, ctl)
	switch action {
	case "pause":
		if !ctl.started || ctl.cancelled {
			c.mu.Unlock()
			return errors.New("任务未在运行")
		}
		ctl.paused = true
		t.Status = "paused"
		t.Message = "已暂停（当前文件处理完后停下）"
	case "cancel":
		if t.Status == "done" {
			c.mu.Unlock()
			return errors.New("任务已完成")
		}
		ctl.cancelled = true
		ctl.paused = false
		t.Status = "cancelled"
		t.Message = "已取消，已完成文件保留，可继续处理剩余文件"
	case "delete":
		if ctl.started {
			c.mu.Unlock()
			return errors.New("当前任务尚未结束，请先取消并等待处理停止（已保存产物保留）")
		}
		previousTasks := c.tasks
		c.tasks = slices.Clone(c.tasks)
		for i, x := range c.tasks {
			if x.ID == id {
				c.tasks = slices.Delete(c.tasks, i, i+1)
				break
			}
		}
		delete(c.controls, id)
		err := c.persistLocked()
		if err != nil {
			c.tasks = previousTasks
			c.controls[id] = ctl
			err = failedTaskChange(err)
		}
		c.mu.Unlock()
		return err
	case "resume", "retry":
		if ctl.started {
			if ctl.cancelled && action == "resume" {
				// Revive a task cancelled while still queued behind
				// another batch; its runner has not drained yet.
				ctl.cancelled, ctl.paused = false, false
				t.Status = "queued"
				t.Message = "等待处理…"
				break
			}
			if ctl.paused && action == "resume" {
				ctl.paused = false
				t.Status = "running"
				t.Message = "继续处理…"
				break
			}
			stopping := ctl.paused || ctl.cancelled
			c.mu.Unlock()
			if stopping {
				return errors.New("当前任务尚未结束，请先取消并等待处理停止（已保存产物保留）")
			}
			return errors.New("任务已在运行")
		}
		// No runner owns this task now. Edit a detached item list until
		// persistence succeeds; running pause/cancel/resume only change
		// the task header and control, and require no item-list copy.
		t.Items = slices.Clone(t.Items)
		// For per-file tasks a missing output file can be redone on
		// explicit continue. Whole-batch items instead store a shared
		// directory here; it is never evidence of a missing product.
		// Old shared products are audited via the delivery manifest, not
		// guessed or regenerated by a delayed retry.
		if t.Spec.Op != "convert" {
			for i := range t.Items {
				it := &t.Items[i]
				if it.Status == "done" && it.OutputPath != "" && !fileExists(it.OutputPath) {
					it.Status = "pending"
					it.OutputPath = ""
				}
			}
		}
		t.recount()
		if t.Spec.Op == "convert" && t.Pending == 0 && t.Failed == 0 {
			c.mu.Unlock()
			return errors.New("整批任务已全部处理；可核对交付清单，如需重新生成请新建任务")
		}
		if action == "retry" || t.Pending == 0 {
			reset := 0
			for i := range t.Items {
				if t.Items[i].Status == "failed" {
					t.Items[i].Status = "pending"
					t.Items[i].Error = ""
					reset++
				}
			}
			if reset == 0 && t.Pending == 0 {
				c.mu.Unlock()
				return errors.New("没有可继续或重试的文件")
			}
		}
		ctl.cancelled, ctl.paused, ctl.onlyIndex = false, false, -1
		t.Status = "queued"
		t.Message = "等待处理…"
		t.UpdatedAt = c.stamp()
		if err := c.saveTaskChangeLocked(t, ctl, previous); err != nil {
			c.mu.Unlock()
			return err
		}
		c.launchLocked(t)
		c.mu.Unlock()
		c.notify(t)
		return nil
	default:
		c.mu.Unlock()
		return errors.New("未知任务操作")
	}
	t.UpdatedAt = c.stamp()
	err := c.saveTaskChangeLocked(t, ctl, previous)
	c.mu.Unlock()
	if err == nil {
		c.notify(t)
	}
	return err
}

// RetryItem re-runs one failed (or still pending) file without
// touching the rest of the batch.
func (c *TaskCenter) RetryItem(id string, index int) error {
	c.mu.Lock()
	if c.exitFrozen {
		c.mu.Unlock()
		return errExitDraining
	}
	if c.historyByID(id) != nil {
		c.mu.Unlock()
		return errors.New("旧版记录只读，不能执行或删除；如需转换，请新建任务")
	}
	t := c.findLocked(id)
	if t == nil {
		c.mu.Unlock()
		return errors.New("任务不存在")
	}
	ctl := c.controls[id]
	if ctl.started {
		c.mu.Unlock()
		return errors.New("当前任务尚未结束，请等待本批结束或取消并等待处理停止")
	}
	if index < 0 || index >= len(t.Items) {
		c.mu.Unlock()
		return errors.New("文件序号无效")
	}
	// All multi-input PDF conversions operate on the whole ordered batch.
	// A single-input split or optimize remains a valid single-item operation.
	if t.Spec.Op == "convert" && len(t.Items) > 1 {
		c.mu.Unlock()
		return errors.New("该任务需按原顺序整批处理，不能单独重试一份；请使用「重试整批」")
	}
	item := &t.Items[index]
	if item.Status == "done" {
		if t.Spec.Op == "convert" {
			c.mu.Unlock()
			return errors.New("该文件所属整批任务已处理完成；可核对交付清单，如需重新生成请新建任务")
		}
		if item.OutputPath == "" || fileExists(item.OutputPath) {
			c.mu.Unlock()
			return errors.New("该文件已完成，无需重试")
		}
	}
	previous := captureTaskChange(t, ctl)
	t.Items = slices.Clone(t.Items)
	item = &t.Items[index]
	item.Status = "pending"
	item.Error = ""
	ctl.cancelled, ctl.paused, ctl.onlyIndex = false, false, index
	t.Status = "queued"
	t.Message = "等待重试 " + item.Name
	t.UpdatedAt = c.stamp()
	if err := c.saveTaskChangeLocked(t, ctl, previous); err != nil {
		c.mu.Unlock()
		return err
	}
	c.launchLocked(t)
	c.mu.Unlock()
	c.notify(t)
	return nil
}

// Start launches a freshly created task.
func (c *TaskCenter) Start(id string) error {
	c.mu.Lock()
	if c.exitFrozen {
		c.mu.Unlock()
		return errExitDraining
	}
	if c.historyByID(id) != nil {
		c.mu.Unlock()
		return errors.New("旧版记录只读，不能执行或删除；如需转换，请新建任务")
	}
	t := c.findLocked(id)
	if t == nil {
		c.mu.Unlock()
		return errors.New("任务不存在")
	}
	ctl := c.controls[id]
	if ctl.started {
		c.mu.Unlock()
		return errors.New("任务已在运行")
	}
	ctl.cancelled, ctl.paused, ctl.onlyIndex = false, false, -1
	c.launchLocked(t)
	c.mu.Unlock()
	c.notify(t)
	return nil
}

func (c *TaskCenter) launchLocked(t *BatchTask) {
	ctl := c.controls[t.ID]
	ctl.started = true
	c.wg.Add(1)
	go c.run(t.ID)
}

// AnyRunning reports whether any batch is started (for close prompts).
func (c *TaskCenter) AnyRunning() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, ctl := range c.controls {
		if ctl.started {
			return true
		}
	}
	return false
}

// SuspendAll pauses every started task and persists that state, so
// the program can close mid-batch and resume on next start.
func (c *TaskCenter) SuspendAll() {
	c.mu.Lock()
	for _, t := range c.tasks {
		if ctl := c.controls[t.ID]; ctl != nil && ctl.started && !ctl.cancelled && !ctl.exitAfterCurrent {
			ctl.paused = true
			t.Status = "paused"
			t.Message = "程序关闭，任务已暂停，下次打开可继续"
			t.UpdatedAt = c.stamp()
		}
	}
	c.persistLocked()
	c.mu.Unlock()
}

// Close cancels started tasks and waits for their runners to stop.
func (c *TaskCenter) Close() {
	c.mu.Lock()
	for _, ctl := range c.controls {
		if ctl.started {
			ctl.cancelled = true
			ctl.paused = false
		}
	}
	c.mu.Unlock()
	c.wg.Wait()
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func (c *TaskCenter) flags(id string) (paused, cancelled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctl := c.controls[id]
	if ctl == nil {
		return false, true
	}
	return ctl.paused, ctl.cancelled
}

// waitWhilePaused blocks between files while paused; false = cancelled.
func (c *TaskCenter) waitWhilePaused(id string) bool {
	for {
		c.mu.Lock()
		ctl := c.controls[id]
		stopping := ctl == nil || ctl.cancelled || ctl.exitAfterCurrent
		paused := !stopping && ctl.paused
		c.mu.Unlock()
		if stopping {
			return false
		}
		if !paused {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (c *TaskCenter) setStatus(id, status, message string) {
	c.mu.Lock()
	t := c.findLocked(id)
	if t == nil {
		c.mu.Unlock()
		return
	}
	// A cancel recorded while the runner was busy wins over the
	// runner's own bookkeeping, except for the final summary.
	if ctl := c.controls[id]; status == "running" && (t.Status == "cancelled" || ctl == nil || ctl.exitAfterCurrent) {
		c.mu.Unlock()
		return
	}
	t.Status, t.Message, t.UpdatedAt = status, message, c.stamp()
	c.persistLocked()
	c.mu.Unlock()
	c.notify(t)
}

func (c *TaskCenter) stepMessage(id, message string) {
	c.mu.Lock()
	t := c.findLocked(id)
	if t == nil {
		c.mu.Unlock()
		return
	}
	t.Message = message
	c.mu.Unlock()
	c.notify(t)
}

func (c *TaskCenter) run(id string) {
	defer c.wg.Done()
	c.execMu.Lock()
	defer c.execMu.Unlock()
	// Do not publish a terminal status before the worker has released its
	// files and retry ownership. An immediate retry from the actual UI must
	// see the same state that the terminal event just advertised.
	finalize := false
	stopReason := ""
	defer func() {
		c.mu.Lock()
		t := c.findLocked(id)
		ctl := c.controls[id]
		stoppingForExit := ctl != nil && ctl.exitAfterCurrent
		if ctl != nil {
			ctl.started = false
			ctl.onlyIndex = -1
			ctl.exitAfterCurrent = false
		}
		emit := false
		if t != nil {
			if stoppingForExit && !ctl.cancelled {
				ctl.paused = false
				t.recount()
				if t.Pending > 0 {
					t.Status = "paused"
					t.Message = fmt.Sprintf("已安全暂停：成功 %d，剩余 %d（可继续）", t.Done, t.Pending)
					t.UpdatedAt = c.stamp()
					c.persistLocked()
				} else {
					c.finishLocked(t, ctl)
				}
				emit = true
			} else if finalize || (stopReason != "" && ctl != nil && ctl.cancelled) {
				c.finishLocked(t, ctl)
				emit = true
			} else if stopReason != "" {
				t.Status = "paused"
				t.Message = stopReason
				t.UpdatedAt = c.stamp()
				c.persistLocked()
				emit = true
			}
		}
		c.mu.Unlock()
		if emit {
			c.notify(t)
		}
	}()

	c.mu.Lock()
	t := c.findLocked(id)
	if t == nil {
		c.mu.Unlock()
		return
	}
	spec, outDir := t.Spec, t.OutputDir
	onlyIndex := c.controls[id].onlyIndex
	c.mu.Unlock()

	if _, cancelled := c.flags(id); cancelled {
		finalize = true
		return
	}
	if !c.waitWhilePaused(id) {
		finalize = true
		return
	}
	c.setStatus(id, "running", "处理中…")
	if c.exitRequested(id) {
		finalize = true
		return
	}

	if err := os.MkdirAll(outDir, 0700); err != nil {
		stopReason = "输出目录不可用：" + err.Error() + "（修好后可继续）"
		return
	}

	// Missing components pause the task instead of failing every file:
	// install the component, then continue.
	var engine OcrEngine
	if c.exitRequested(id) {
		finalize = true
		return
	}
	if spec.needsOcr() {
		eng, err := c.engineFactory()
		if err != nil {
			stopReason = err.Error() + "（组件就绪后点继续）"
			return
		}
		engine = eng
		defer engine.Close()
	}
	if c.exitRequested(id) {
		finalize = true
		return
	}
	if spec.Op == "office" {
		// Check once per run before processing any pending source. A
		// corrupt/empty version response is a recoverable component
		// failure, not a per-document conversion error.
		if st := CheckOffice(); !st.Ready {
			stopReason = st.Message + "（修复随包组件后点继续）"
			return
		}
	}

	if c.exitRequested(id) {
		finalize = true
		return
	}
	if spec.Op == "convert" {
		c.runConvert(id, spec, outDir)
		finalize = true
		return
	}

	workRoot, workErr := os.MkdirTemp(outDir, ".doctrans-work-*")
	if workErr != nil {
		stopReason = "无法准备临时工作目录：" + workErr.Error()
		return
	}
	defer os.RemoveAll(workRoot)

	for {
		// Pick the next pending item under lock.
		c.mu.Lock()
		t = c.findLocked(id)
		if t == nil {
			c.mu.Unlock()
			return
		}
		if ctl := c.controls[id]; ctl == nil || ctl.exitAfterCurrent {
			c.mu.Unlock()
			break
		}
		idx := -1
		for i := range t.Items {
			if onlyIndex >= 0 && i != onlyIndex {
				continue
			}
			item := &t.Items[i]
			if item.Status == "done" && item.OutputPath != "" && !fileExists(item.OutputPath) {
				// Product was deleted after completion: redo it.
				item.Status = "pending"
				item.OutputPath = ""
			}
			if item.Status == "pending" {
				idx = i
				break
			}
		}
		if idx < 0 {
			c.mu.Unlock()
			break
		}
		item := t.Items[idx]
		total := len(t.Items)
		c.mu.Unlock()

		if !c.waitWhilePaused(id) {
			break
		}
		if _, cancelled := c.flags(id); cancelled {
			break
		}

		c.mu.Lock()
		t = c.findLocked(id)
		if t == nil || idx >= len(t.Items) {
			c.mu.Unlock()
			return
		}
		if ctl := c.controls[id]; ctl == nil || ctl.exitAfterCurrent || ctl.cancelled {
			c.mu.Unlock()
			break
		}
		it := &t.Items[idx]
		it.Status = "running"
		it.Attempts++
		it.StartedAt = c.stamp()
		it.Error = ""
		t.Message = fmt.Sprintf("处理 %d / %d：%s", idx+1, total, it.Name)
		t.UpdatedAt = c.stamp()
		c.maybePersistLocked()
		c.mu.Unlock()
		c.notify(t)

		workDir := filepath.Join(workRoot, fmt.Sprint(idx))
		os.MkdirAll(workDir, 0700)
		convert := c.convertOne
		if convert == nil {
			convert = convertOneReal
		}
		sourcePath := item.Path
		if item.WatchSnapshot != "" {
			sourcePath = item.WatchSnapshot
		}
		outcome, err := convert(spec,
			File{Path: sourcePath, Kind: item.Kind, Size: item.Size},
			workDir, engine,
			func(step string) { c.stepMessage(id, step) },
			func() bool { _, cancelled := c.flags(id); return cancelled })
		os.RemoveAll(workDir)

		var tmp, outPath string
		var digest string
		if err == nil {
			tmp, err = stageProduct(outDir, bytes.NewReader(outcome.data))
			if err == nil {
				digest = fmt.Sprintf("%x", sha256.Sum256(outcome.data))
			}
		}
		// Serialize only the publication with cancel. Expensive writes and
		// fsync happen before the lock; a cancelled job leaves no product.
		c.mu.Lock()
		cancelled := c.controls[id] == nil || c.controls[id].cancelled
		if err == nil {
			if cancelled {
				err = errors.New("任务已取消，未写入输出")
			} else {
				outPath, err = publishAvailable(tmp, filepath.Join(outDir, item.OutputName))
			}
		}
		if tmp != "" {
			_ = os.Remove(tmp)
		}
		t = c.findLocked(id)
		if t == nil {
			c.mu.Unlock()
			return
		}
		it = &t.Items[idx]
		it.FinishedAt = c.stamp()
		switch {
		case err == nil:
			it.Status = "done"
			it.OutputPath = outPath
			it.OutputName = filepath.Base(outPath)
			it.OutputSHA256 = digest
			it.Pages = outcome.pages
			it.Bytes = int64(len(outcome.data))
			it.Preview = outcome.preview
		case cancelled:
			it.Status = "pending" // interrupted, not a failure
			it.Error = ""
		default:
			it.Status = "failed"
			it.Error = err.Error()
		}
		t.UpdatedAt = c.stamp()
		c.maybePersistLocked()
		donePath := ""
		if err == nil {
			donePath = outPath
		}
		hook := c.onItemDone
		c.mu.Unlock()
		c.notify(t)
		if hook != nil && donePath != "" {
			hook(donePath)
		}
		if cancelled {
			break
		}
	}
	finalize = true
}

// runConvert executes a whole-batch PDF operation (images/merge/split/
// optimize). It cannot pause or cancel mid-flight (pdfcpu has no such
// hook); pause/cancel apply before it starts, and a failure can be
// retried as a whole. Already-done items are skipped on resume.
func (c *TaskCenter) runConvert(id string, spec BatchSpec, outDir string) {
	c.mu.Lock()
	t := c.findLocked(id)
	if ctl := c.controls[id]; t == nil || ctl == nil || ctl.exitAfterCurrent {
		c.mu.Unlock()
		return
	}
	files := make([]File, len(t.Items))
	allDone := true
	for i, it := range t.Items {
		files[i] = File{Path: it.Path, Kind: it.Kind, Size: it.Size}
		if it.Status != "done" {
			allDone = false
		}
	}
	c.mu.Unlock()
	if allDone {
		return
	}
	result, err := Convert(files, spec.ConvertOp, outDir,
		func(step string) { c.stepMessage(id, step) })
	c.mu.Lock()
	t = c.findLocked(id)
	if t == nil {
		c.mu.Unlock()
		return
	}
	if err != nil {
		t.WholeOutcome = "failed" // retain any earlier independently recorded products, not a new successful delivery
	} else if result.NoGain {
		t.WholeOutcome = "no-gain"
		t.Products = nil
	} else {
		t.WholeOutcome = "produced"
		t.Products = slices.Clone(result.Products)
	}
	for i := range t.Items {
		it := &t.Items[i]
		it.Attempts++
		it.FinishedAt = c.stamp()
		if err != nil {
			it.Status = "failed"
			it.Error = err.Error()
		} else {
			it.Status = "done"
			it.Error = ""
			it.OutputPath = result.Dir
			it.Pages = result.Pages
			it.Bytes = result.Bytes
		}
	}
	if err == nil && result.Message != "" {
		t.Message = result.Message
	}
	t.UpdatedAt = c.stamp()
	c.persistLocked()
	c.mu.Unlock()
	c.notify(t)
}

// finishLocked commits item totals while retry ownership is released under the same lock.
func (c *TaskCenter) finishLocked(t *BatchTask, ctl *batchControl) {
	t.recount()
	switch {
	case ctl != nil && ctl.cancelled:
		t.Status = "cancelled"
		t.Message = fmt.Sprintf("已取消：成功 %d，失败 %d，剩余 %d（可继续）",
			t.Done, t.Failed, t.Pending)
	case t.Failed > 0:
		t.Status = "failed"
		retryHint := "可重试失败文件"
		if t.Spec.Op == "convert" && len(t.Items) > 1 {
			retryHint = "可重试整批"
		}
		t.Message = fmt.Sprintf("完成但有失败：成功 %d，失败 %d（%s）· %s",
			t.Done, t.Failed, retryHint, t.OutputDir)
	case t.Pending > 0:
		t.Status = "paused"
		t.Message = fmt.Sprintf("已暂停：成功 %d，剩余 %d（可继续）", t.Done, t.Pending)
	default:
		t.Status = "done"
		if t.Spec.Op != "convert" || t.Message == "" || t.Message == "处理中…" {
			t.Message = fmt.Sprintf("成功 %d 个文件 · %s", t.Done, t.OutputDir)
		}
	}
	t.UpdatedAt = c.stamp()
	c.persistLocked()
}

// convertOneReal converts a single file for the per-file task types,
// reusing the same internals as the one-shot batch tools. It returns
// the product bytes; the runner writes them atomically.
func convertOneReal(spec BatchSpec, file File, workDir string, engine OcrEngine,
	step func(string), cancelled func() bool) (convertOutcome, error) {
	switch spec.Op {
	case "process":
		data, _, err := processOne(file, spec.Image)
		return convertOutcome{data: data, pages: productPageCount(data)}, err
	case "ocr":
		var pages []ocrPage
		var err error
		if strings.EqualFold(filepath.Ext(file.Path), ".pdf") {
			pages, err = ocrPdfFile(engine, file, spec.Ocr, workDir, step, cancelled)
		} else {
			pages, err = ocrImageFile(engine, file, spec.Ocr, workDir)
		}
		if err != nil {
			return convertOutcome{}, err
		}
		data, err := buildDoubleLayerPDF(pages)
		return convertOutcome{data: data, pages: len(pages)}, err
	case "ofd":
		var pages []ofdPage
		var err error
		switch strings.ToLower(filepath.Ext(file.Path)) {
		case ".pdf":
			pages, err = ofdPdfPages(engine, file, spec.Ofd, workDir, step, cancelled)
		case ".jpg", ".jpeg", ".png", ".bmp", ".tif", ".tiff":
			pages, err = ofdImagePages(engine, file, spec.Ofd, workDir)
		default:
			err = fmt.Errorf("OFD 输出不支持 %s 文件（Office 文档请用「Office 转换」）",
				filepath.Ext(file.Path))
		}
		if err != nil {
			return convertOutcome{}, err
		}
		data, err := buildOFD(pages)
		if err == nil {
			err = validateOFD(data, len(pages))
		}
		return convertOutcome{data: data, pages: len(pages)}, err
	case "office":
		return convertOfficeOne(spec, file, workDir, engine, step, cancelled)
	case "table":
		ocrOpts := OcrOptions{DPI: 300, Deskew: spec.Table.Deskew}
		var pages []ocrPage
		var err error
		if strings.EqualFold(filepath.Ext(file.Path), ".pdf") {
			pages, err = recognizePDF(engine, file, ocrOpts, workDir, false, step, cancelled)
		} else {
			pages, err = ocrImageFile(engine, file, ocrOpts, workDir)
		}
		if err != nil {
			return convertOutcome{}, err
		}
		base := strings.TrimSuffix(filepath.Base(file.Path), filepath.Ext(file.Path))
		var sheets []xlsxSheet
		for p, page := range pages {
			grid := clusterTable(page.items, float64(page.imgW))
			if len(grid) == 0 {
				grid = [][]string{{""}}
			}
			sheets = append(sheets, xlsxSheet{
				Name: fmt.Sprintf("%s-p%d", base, p+1), Rows: grid})
		}
		var data []byte
		if spec.Table.Format == "xlsx" {
			data, err = writeXLSX(sheets)
		} else {
			data = tableCSV(sheets)
		}
		return convertOutcome{data: data, pages: len(pages),
			preview: previewSheets(sheets)}, err
	}
	return convertOutcome{}, errors.New("未知任务类型")
}

func convertOfficeOne(spec BatchSpec, file File, workDir string, engine OcrEngine,
	step func(string), cancelled func() bool) (convertOutcome, error) {
	if !officeExts[strings.ToLower(filepath.Ext(file.Path))] {
		return convertOutcome{}, fmt.Errorf("不支持 %s 文件，请添加 Word/Excel/PPT 文档",
			filepath.Ext(file.Path))
	}
	soffice, err := findLibreOffice()
	if err != nil {
		return convertOutcome{}, err
	}
	pdfPath, err := officeToPdf(soffice, file, workDir)
	if err != nil {
		return convertOutcome{}, err
	}
	if spec.Office.Output == "pdf" {
		data, err := os.ReadFile(pdfPath)
		if err != nil {
			return convertOutcome{}, err
		}
		n, _ := api.PageCountFile(pdfPath)
		return convertOutcome{data: data, pages: n}, nil
	}
	pages, err := officePDFPages(engine, pdfPath, spec.Office, workDir, step, cancelled)
	if err != nil {
		return convertOutcome{}, err
	}
	data, err := buildOFD(pages)
	if err == nil {
		err = validateOFD(data, len(pages))
	}
	return convertOutcome{data: data, pages: len(pages)}, err
}
