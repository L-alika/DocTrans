package core

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// New whole-batch PDF work records verified outputs exactly once. Per-file
// tasks retain their existing OutputSHA256/Pages/Bytes. Never invent old
// product identities by enumerating the contents of an output directory.
type BatchProduct struct {
	Name, Path, SHA256 string
	Pages              int
	Bytes              int64
}

const deliveryMaxRows = 20000
const deliveryHashBudget int64 = 2 << 30
const deliveryCSVLimit int64 = 64 << 20

var ErrDeliveryCancelled = errors.New("已取消交付清单核对或导出，未发布新清单")
var errDeliveryStale = errors.New("任务或文件核对结果在确认后已改变，请重新核对；未发布清单")

func deliveryCancelled(cancel func() bool) bool { return cancel != nil && cancel() }
func deliveryDigestBytes(b []byte) string       { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func deliveryValidHash(s string) bool           { b, e := hex.DecodeString(s); return e == nil && len(b) == 32 }

func deliveryStableDigest(f *os.File, st os.FileInfo, filePath string, cancel func() bool) (string, error) {
	if _, e := f.Seek(0, io.SeekStart); e != nil {
		return "", e
	}
	h := sha256.New()
	r := io.LimitReader(f, st.Size()+1)
	buf := make([]byte, 128<<10)
	var total int64
	for {
		if deliveryCancelled(cancel) {
			return "", ErrDeliveryCancelled
		}
		n, e := r.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
			total += int64(n)
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return "", e
		}
		if n == 0 {
			return "", io.ErrNoProgress
		}
	}
	end, e := f.Stat()
	if e != nil {
		return "", e
	}
	named, e := os.Lstat(filePath)
	if e != nil {
		return "", e
	}
	if total != st.Size() || !end.Mode().IsRegular() || !named.Mode().IsRegular() || !os.SameFile(st, end) || !os.SameFile(end, named) || end.Size() != st.Size() || named.Size() != st.Size() || !end.ModTime().Equal(st.ModTime()) || !named.ModTime().Equal(st.ModTime()) {
		return "", errors.New("文件核对时发生变化")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Reuse the existing derivative safety checks on the same open read-only
// handle whose bytes are hashed. No second open of a potentially replaced
// output between PDF validation and recording its digest.
func verifiedBatchPDFProduct(filePath string) (BatchProduct, error) {
	f, _, e := openWatchFile(filePath)
	if e != nil {
		return BatchProduct{}, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() == int64(^uint64(0)>>1) {
		return BatchProduct{}, errors.New("待核验 PDF 非有效普通文件")
	}
	ctx, e := readPDFForDerivation(f, st.Size(), model.NewDefaultConfiguration(), pdfRewrite)
	if e != nil {
		return BatchProduct{}, e
	}
	hash, e := deliveryStableDigest(f, st, filePath, nil)
	if e != nil {
		return BatchProduct{}, e
	}
	return BatchProduct{Name: filepath.Base(filePath), Path: filePath, SHA256: hash, Pages: ctx.PageCount, Bytes: st.Size()}, nil
}

type DeliveryIssue struct{ Name, State string }
type DeliveryReview struct {
	Version, CheckedAt                                                                  string
	Inputs, Succeeded, Failed, Pending, Running, Skipped                                int
	Products, Matching, Missing, Changed, Unverified, Unknown, Unresolved, SourceIssues int
	Issues                                                                              []DeliveryIssue
}
type DeliveryReceipt struct {
	Cancelled bool
	Path      string
	Rows      int
	Review    DeliveryReview
}
type deliveryRow struct {
	Kind, Ref, Name, FullPath     string
	Status, Check, Reason, Detail string
	RecordBytes, ActualBytes      int64
	HasRecordSize, HasActualSize  bool
	Pages, Attempts               int
	ExpectedSHA, ActualSHA        string
}

type deliveryModel struct {
	Review                                                                                DeliveryReview
	TaskID, TaskType, TaskState, Source, TaskCreated, TaskUpdated, Revision, WholeOutcome string
	Rows                                                                                  []deliveryRow
}

// Deliberately exclude preview data and internal watch snapshots; this
// snapshot describes only the currently stored user-facing delivery records.
func deliveryTaskRevision(t BatchTask) string {
	type item struct {
		Path, Name, Status, Error, OutputName, OutputPath, OutputSHA256, StartedAt, FinishedAt string
		Size, Bytes                                                                            int64
		Attempts, Pages                                                                        int
	}
	data := struct {
		ID, Name, Status, Source, OutputDir, CreatedAt, UpdatedAt, WholeOutcome, Op, ConvertOp string
		Items                                                                                  []item
		Products                                                                               []BatchProduct
	}{
		ID: t.ID, Name: t.Name, Status: t.Status, Source: t.Source, OutputDir: t.OutputDir, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, WholeOutcome: t.WholeOutcome, Op: t.Spec.Op, ConvertOp: t.Spec.ConvertOp, Products: t.Products,
	}
	for _, it := range t.Items {
		data.Items = append(data.Items, item{it.Path, it.Name, it.Status, it.Error, it.OutputName, it.OutputPath, it.OutputSHA256, it.StartedAt, it.FinishedAt, it.Size, it.Bytes, it.Attempts, it.Pages})
	}
	b, _ := json.Marshal(data)
	return deliveryDigestBytes(b)
}
func (c *TaskCenter) deliveryTaskLocked(id string) (BatchTask, error) {
	t := c.findLocked(id)
	if t == nil {
		t = c.historyByID(id)
	}
	if t == nil {
		return BatchTask{}, errors.New("任务不存在，请刷新任务中心")
	}
	if ctl := c.controls[id]; (ctl != nil && ctl.started) || t.Status == "running" || t.Status == "queued" {
		return BatchTask{}, errors.New("当前批次仍在执行，请等任务结束或取消后再核对（已完成产物会保留）")
	}
	if len(t.Items) == 0 {
		return BatchTask{}, errors.New("该记录没有可导出的文件明细")
	}
	if len(t.Items) > deliveryMaxRows || len(t.Products) > deliveryMaxRows-len(t.Items) {
		return BatchTask{}, errors.New("交付清单超过 20000 行安全上限，请按较小批次处理")
	}
	return snapshotTask(t), nil
}
func (c *TaskCenter) deliverySnapshot(id string) (BatchTask, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deliveryTaskLocked(id)
}
func deliveryLeaf(name string) string {
	if name == "" {
		return ""
	}
	n := path.Base(strings.ReplaceAll(name, "\\", "/"))
	if n == "." || n == "/" {
		return ""
	}
	return n
}
func deliveryName(p, n string) string {
	if leaf := deliveryLeaf(p); leaf != "" {
		return leaf
	}
	if leaf := deliveryLeaf(n); leaf != "" {
		return leaf
	}
	return "未记录名称"
}

var deliveryMintedID = regexp.MustCompile(`^\d{8}-\d{6}-\d+-[0-9a-f]{6}$`)

func deliveryPublicID(id string) string {
	if deliveryMintedID.MatchString(id) {
		return id
	}
	return "记录-" + deliveryDigestBytes([]byte(id))[:16]
}
func deliverySafeTime(value string) string {
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339Nano} {
		if ts, e := time.Parse(layout, value); e == nil {
			return ts.Format(layout)
		}
	}
	return ""
}
func deliverySafeType(s BatchSpec) string {
	switch s.Op {
	case "process", "ocr", "ofd", "office", "table":
		return s.label()
	case "convert":
		switch s.ConvertOp {
		case "images", "merge", "split", "optimize":
			return s.label()
		}
	}
	return "旧版或未知类型"
}
func deliveryState(s string) string {
	return map[string]string{"done": "已完成", "failed": "失败", "cancelled": "已取消", "archived": "旧版只读", "paused": "已暂停", "pending": "未处理", "running": "处理中", "queued": "待处理"}[s]
}
func deliveryErrReason(s string) string {
	lower := strings.ToLower(s)
	switch {
	case s == "":
		return "未记录具体原因"
	case strings.Contains(s, "加密") || strings.Contains(s, "签名") || strings.Contains(s, "保护") || strings.Contains(lower, "protected") || strings.Contains(lower, "encrypt"):
		return "安全保护或签名限制"
	case strings.Contains(s, "不存在") || strings.Contains(s, "找不到") || strings.Contains(lower, "no such file") || strings.Contains(lower, "not found"):
		return "文件或组件不存在"
	case strings.Contains(s, "权限") || strings.Contains(lower, "access denied") || strings.Contains(lower, "permission denied"):
		return "访问权限不足"
	case strings.Contains(s, "组件") || strings.Contains(s, "授权") || strings.Contains(lower, "license"):
		return "组件或授权不可用"
	case strings.Contains(s, "已变动") || strings.Contains(s, "无法读取") || strings.Contains(s, "重新扫描"):
		return "原件发生变化或无法读取，请重新扫描"
	case strings.Contains(s, "损坏") || strings.Contains(s, "解码") || strings.Contains(s, "格式") || strings.Contains(s, "校验") || strings.Contains(lower, "invalid"):
		return "输入格式、解码或校验失败"
	case strings.Contains(s, "冲突") || strings.Contains(s, "同名") || strings.Contains(lower, "already exists"):
		return "输出名称冲突"
	default:
		return "处理失败（在任务中心查看具体错误）"
	}
}
func deliverySource(it BatchItem, index int, noGain bool) deliveryRow {
	row := deliveryRow{Kind: "原件", Ref: strconv.Itoa(index + 1), Name: deliveryName(it.Path, it.Name), FullPath: it.Path, Status: deliveryState(it.Status), RecordBytes: it.Size, HasRecordSize: it.Size > 0, Attempts: it.Attempts}
	if row.Status == "" {
		row.Status = "未知记录状态"
	}
	if noGain && it.Status == "done" {
		row.Status = "无体积收益，未生成副本"
	}
	if it.Status == "failed" {
		row.Reason = deliveryErrReason(it.Error)
		row.Detail = it.Error
	}
	if it.Path == "" || !filepath.IsAbs(it.Path) {
		row.Check = "路径缺失或非绝对路径，未核对"
		return row
	}
	st, e := os.Lstat(it.Path)
	switch {
	case errors.Is(e, os.ErrNotExist):
		row.Check = "原件路径不存在"
	case e != nil || !st.Mode().IsRegular():
		row.Check = "原件当前无法确认（非普通文件或不可读）"
	default:
		row.ActualBytes = st.Size()
		row.HasActualSize = true
		if row.HasRecordSize && row.RecordBytes != row.ActualBytes {
			row.Check = "存在，但大小已改变（内容未核对）"
		} else {
			row.Check = "存在（内容与历史身份未核对）"
		}
	}
	return row
}

func deliveryCheckProduct(p BatchProduct, ref, label string, budget *int64, cancel func() bool) (row deliveryRow, err error) {
	row = deliveryRow{Kind: "产物", Ref: ref, Name: deliveryName(p.Path, p.Name), FullPath: p.Path, Status: label, RecordBytes: p.Bytes, HasRecordSize: p.Bytes > 0, Pages: p.Pages}
	if deliveryValidHash(p.SHA256) {
		row.ExpectedSHA = strings.ToLower(p.SHA256)
	}
	if deliveryCancelled(cancel) {
		return row, ErrDeliveryCancelled
	}
	if p.Path == "" || !filepath.IsAbs(p.Path) {
		row.Check = "未核实：路径缺失或不明确"
		return row, nil
	}
	st, e := os.Lstat(p.Path)
	switch {
	case errors.Is(e, os.ErrNotExist):
		row.Check = "缺失"
		return row, nil
	case e != nil || !st.Mode().IsRegular():
		row.Check = "未核实：非普通文件或路径不可读"
		return row, nil
	}
	row.ActualBytes = st.Size()
	row.HasActualSize = true
	if row.HasRecordSize && p.Bytes != st.Size() {
		row.Check = "已改变：大小不同"
		return row, nil
	}
	if row.ExpectedSHA == "" {
		row.Check = "存在，缺少历史 SHA-256 凭据"
		return row, nil
	}
	if st.Size() < 0 || st.Size() > *budget || st.Size() == int64(^uint64(0)>>1) {
		row.Check = "未核实：超本次 2 GiB 哈希预算"
		return row, nil
	}
	*budget -= st.Size()
	f, _, e := openWatchFile(p.Path)
	if e != nil {
		row.Check = "未核实：文件不可读或已变化"
		return row, nil
	}
	defer f.Close()
	opened, e := f.Stat()
	if e != nil || !os.SameFile(st, opened) || !opened.ModTime().Equal(st.ModTime()) || opened.Size() != st.Size() {
		row.Check = "未核实：核对时文件已变化"
		return row, nil
	}
	digest, e := deliveryStableDigest(f, opened, p.Path, cancel)
	if errors.Is(e, ErrDeliveryCancelled) {
		return row, e
	}
	if e != nil {
		row.Check = "未核实：读取期间文件已变化或读取失败"
		return row, nil
	}
	row.ActualSHA = digest
	if digest != row.ExpectedSHA {
		row.Check = "已改变：SHA-256 不一致"
	} else {
		row.Check = "历史 SHA-256 一致"
	}
	return row, nil
}

func deliveryPathKey(p string) string {
	if p == "" {
		return ""
	}
	// Deduplicate exactly recorded paths, not merely similarly named files.
	// No directory enumeration, link resolution, or conflation of distinct case-sensitive files.
	return filepath.Clean(p)
}
func deliveryReference(ref, p, label string) deliveryRow {
	row := deliveryRow{Kind: "未核实历史引用", Ref: ref, Name: deliveryName(p, ""), FullPath: p, Status: label, Check: "无法从历史记录确认逐产物清单；不统计为实际产物"}
	if filepath.IsAbs(p) {
		st, e := os.Lstat(p)
		switch {
		case errors.Is(e, os.ErrNotExist):
			row.Check = "记录路径缺失；逐产物明细未知"
		case e != nil:
			row.Check = "记录路径不可核实；逐产物明细未知"
		case st.IsDir():
			row.Check = "记录目录存在；逐产物明细未知（不枚举目录）"
		case st.Mode().IsRegular():
			row.Check = "记录文件存在；逐产物明细无法确认"
		default:
			row.Check = "记录路径非普通文件；逐产物明细未知"
		}
	}
	return row
}
func deliveryProductKey(t BatchTask, p BatchProduct) bool {
	if p.Path == "" || p.Name == "" || !filepath.IsAbs(p.Path) || !filepath.IsAbs(t.OutputDir) || filepath.Base(p.Path) != p.Name {
		return false
	}
	rel, e := filepath.Rel(t.OutputDir, p.Path)
	return e == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
func deliveryIssue(r *DeliveryReview, row deliveryRow) {
	if len(r.Issues) < 12 {
		r.Issues = append(r.Issues, DeliveryIssue{Name: row.Name, State: row.Check})
	}
}

func (c *TaskCenter) prepareDelivery(id string, cancel func() bool) (deliveryModel, error) {
	t, e := c.deliverySnapshot(id)
	if e != nil {
		return deliveryModel{}, e
	}
	d := deliveryModel{TaskID: deliveryPublicID(t.ID), TaskState: deliveryState(t.Status), TaskType: deliverySafeType(t.Spec), TaskCreated: deliverySafeTime(t.CreatedAt), TaskUpdated: deliverySafeTime(t.UpdatedAt), Revision: deliveryTaskRevision(t), WholeOutcome: t.WholeOutcome, Source: "本机任务"}
	if d.TaskType == "" {
		d.TaskType = "旧版未知类型"
	}
	if d.TaskState == "" {
		d.TaskState = "未知记录状态"
	}
	if strings.HasPrefix(t.Source, "watch:") {
		d.Source = "监控任务"
	} else if t.Status == "archived" {
		d.Source = "旧版只读"
	}
	d.Review.Inputs = len(t.Items)
	d.Review.Issues = []DeliveryIssue{}
	noGain := t.WholeOutcome == "no-gain" && t.Spec.Op == "convert" && t.Spec.ConvertOp == "optimize" && len(t.Products) == 0
	whole := t.Spec.Op == "convert" || t.WholeOutcome != "" || len(t.Products) > 0
	for i, it := range t.Items {
		if deliveryCancelled(cancel) {
			return deliveryModel{}, ErrDeliveryCancelled
		}
		row := deliverySource(it, i, noGain)
		d.Rows = append(d.Rows, row)
		if row.Check != "存在（内容与历史身份未核对）" {
			d.Review.SourceIssues++
			deliveryIssue(&d.Review, row)
		}
		switch it.Status {
		case "done":
			if noGain {
				d.Review.Skipped++
			} else {
				d.Review.Succeeded++
			}
		case "failed":
			d.Review.Failed++
		case "running":
			d.Review.Running++
		default:
			d.Review.Pending++
		}
	}
	budget := deliveryHashBudget
	seen := map[string]int{}
	appendRef := func(ref, p, label string) {
		k := deliveryPathKey(p)
		if k != "" {
			if idx, ok := seen[k]; ok {
				d.Rows[idx].Ref += ";" + ref
				return
			}
			seen[k] = len(d.Rows)
		}
		row := deliveryReference(ref, p, label)
		d.Rows = append(d.Rows, row)
		d.Review.Unresolved++
		deliveryIssue(&d.Review, row)
	}
	appendProduct := func(p BatchProduct, ref, label string) error {
		k := deliveryPathKey(p.Path)
		if k != "" {
			if idx, ok := seen[k]; ok {
				prev := &d.Rows[idx]
				prev.Ref += ";" + ref
				// Conflicting records for a single path cannot establish one delivery.
				if prev.Kind == "产物" && (prev.ExpectedSHA != "" && prev.ExpectedSHA != strings.ToLower(p.SHA256) || prev.HasRecordSize && p.Bytes > 0 && prev.RecordBytes != p.Bytes || prev.Pages > 0 && p.Pages > 0 && prev.Pages != p.Pages) {
					prev.Check = "未核实：该路径存在互相冲突的历史记录"
					prev.ActualSHA = ""
				}
				return nil
			}
			seen[k] = len(d.Rows)
		}
		row, e := deliveryCheckProduct(p, ref, label, &budget, cancel)
		if e != nil {
			return e
		}
		d.Rows = append(d.Rows, row)
		return nil
	}
	if whole && len(t.Products) > 0 {
		for _, p := range t.Products {
			label := "整批已记录产物"
			if t.WholeOutcome != "produced" {
				label = "较早或状态不明的已记录产物"
			}
			if !deliveryProductKey(t, p) {
				appendRef("整批", p.Path, "产物路径记录异常")
				continue
			}
			if e = appendProduct(p, "整批", label); e != nil {
				return deliveryModel{}, e
			}
		}
	} else if whole {
		if !noGain {
			for i, it := range t.Items {
				if it.OutputPath != "" {
					appendRef(strconv.Itoa(i+1), it.OutputPath, "旧整批路径")
				}
			}
			if t.Status == "done" && d.Review.Unresolved == 0 {
				appendRef("整批", "", "缺少历史逐产物记录")
			}
		}
	} else {
		for i, it := range t.Items {
			if deliveryCancelled(cancel) {
				return deliveryModel{}, ErrDeliveryCancelled
			}
			ref := strconv.Itoa(i + 1)
			if it.OutputPath == "" {
				if it.Status == "done" {
					appendRef(ref, "", "记录已完成但没有产物路径")
				}
				continue
			}
			if st, e := os.Lstat(it.OutputPath); e == nil && st.IsDir() {
				appendRef(ref, it.OutputPath, "历史路径为目录")
				continue
			} else if t.Status == "archived" && !deliveryValidHash(it.OutputSHA256) && (e != nil || !st.Mode().IsRegular()) {
				// Old Java paths did not encode file vs. directory. An absent or
				// nonregular historical path is not a known missing artifact.
				appendRef(ref, it.OutputPath, "历史路径类型无法确认")
				continue
			}
			label := "该原件的已记录产物"
			if it.Status != "done" {
				label = "非成功状态的较早产物记录"
			}
			if e = appendProduct(BatchProduct{Name: it.OutputName, Path: it.OutputPath, SHA256: it.OutputSHA256, Pages: it.Pages, Bytes: it.Bytes}, ref, label); e != nil {
				return deliveryModel{}, e
			}
		}
	}
	if len(d.Rows) > deliveryMaxRows {
		return deliveryModel{}, errors.New("交付清单超过 20000 行安全上限")
	}
	for _, row := range d.Rows {
		if row.Kind != "产物" {
			continue
		}
		d.Review.Products++
		switch {
		case row.Check == "历史 SHA-256 一致":
			d.Review.Matching++
		case row.Check == "缺失":
			d.Review.Missing++
		case strings.HasPrefix(row.Check, "已改变"):
			d.Review.Changed++
		case strings.Contains(row.Check, "缺少历史"):
			d.Review.Unverified++
		default:
			d.Review.Unknown++
		}
		if row.Check != "历史 SHA-256 一致" {
			deliveryIssue(&d.Review, row)
		}
	}
	if deliveryCancelled(cancel) {
		return deliveryModel{}, ErrDeliveryCancelled
	}
	fresh, e := c.deliverySnapshot(id)
	if e != nil || deliveryTaskRevision(fresh) != d.Revision {
		return deliveryModel{}, errDeliveryStale
	}
	// Bind both the stored task record and the observed file states. No
	// timestamp in the digest, so the same tested states may be explicitly exported.
	b, _ := json.Marshal(d)
	d.Review.Version = deliveryDigestBytes(b)
	d.Review.CheckedAt = time.Now().Format(time.RFC3339Nano)
	return d, nil
}
func (c *TaskCenter) ReviewBatchDelivery(id string, cancel func() bool) (DeliveryReview, error) {
	d, e := c.prepareDelivery(id, cancel)
	return d.Review, e
}

// Delivery CSV is a human-readable, one-way snapshot, not a re-import
// format. Use RFC 4180 quoting and apostrophe-protect text on dangerous
// leading characters (including spacers, controls, BOM and fullwidth signs).
func deliveryCell(s string) string {
	if s == "" {
		return s
	}
	r, _ := utf8.DecodeRuneInString(s)
	protect := strings.ContainsRune("'=+-@＝＋－＠", r) || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	// Avoid binary NUL/control bytes in a UTF-8 text CSV; preserve actual
	// line breaks and tabs using standard CSV quoting. Non-text legacy
	// control characters are made visible rather than discarded.
	s = strings.ToValidUTF8(s, "�")
	if strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\t' && r != '\r' && r != '\n' }) >= 0 {
		var b strings.Builder
		for _, c := range s {
			if unicode.IsControl(c) && c != '\t' && c != '\r' && c != '\n' {
				fmt.Fprintf(&b, "\\u%04X", c)
			} else {
				b.WriteRune(c)
			}
		}
		s = b.String()
	}
	if protect {
		return "'" + s
	}
	return s
}

type deliveryBoundedWriter struct {
	w         io.Writer
	remaining int64
}

func (w *deliveryBoundedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, errors.New("交付清单超过 64 MiB 安全上限；未发布，请缩小批次或不包含详细错误")
	}
	n, e := w.w.Write(p)
	w.remaining -= int64(n)
	if e == nil && n != len(p) {
		e = io.ErrShortWrite
	}
	return n, e
}

var deliveryHeader = []string{"清单版本", "核对时间", "任务ID", "任务类型", "任务状态", "任务来源", "任务创建时间", "任务更新时间", "行类型", "原件序号", "文件名称", "完整路径（可选）", "记录状态", "核对结果", "记录字节数", "当前字节数", "记录页数（产物）", "尝试次数（原件）", "失败原因", "详细错误（可选）", "历史SHA-256（产物）", "当前SHA-256（产物）"}

func deliveryNum(n int64, known bool) string {
	if !known {
		return ""
	}
	return strconv.FormatInt(n, 10)
}
func deliveryCSV(w io.Writer, d deliveryModel, includePaths bool, cancel func() bool) error {
	w = &deliveryBoundedWriter{w: w, remaining: deliveryCSVLimit}
	if _, e := io.WriteString(w, "\ufeff"); e != nil {
		return e
	}
	cw := csv.NewWriter(w)
	if e := cw.Write(deliveryHeader); e != nil {
		return e
	}
	for _, r := range d.Rows {
		if deliveryCancelled(cancel) {
			return ErrDeliveryCancelled
		}
		p, detail := "", ""
		if includePaths {
			p = r.FullPath
			detail = r.Detail
		}
		row := []string{"DT-DELIVERY-1", d.Review.CheckedAt, d.TaskID, d.TaskType, d.TaskState, d.Source, d.TaskCreated, d.TaskUpdated, r.Kind, r.Ref, r.Name, p, r.Status, r.Check, deliveryNum(r.RecordBytes, r.HasRecordSize), deliveryNum(r.ActualBytes, r.HasActualSize), deliveryNum(int64(r.Pages), r.Kind == "产物" && r.Pages > 0), deliveryNum(int64(r.Attempts), r.Kind == "原件"), r.Reason, detail, r.ExpectedSHA, r.ActualSHA}
		for i, v := range row {
			row[i] = deliveryCell(v)
		}
		if e := cw.Write(row); e != nil {
			return e
		}
	}
	cw.Flush()
	return cw.Error()
}
func (c *TaskCenter) ExportBatchDelivery(id, version, parent string, includePaths bool, cancel func() bool) (DeliveryReceipt, error) {
	if !deliveryValidHash(version) {
		return DeliveryReceipt{}, errors.New("请先核对任务交付清单")
	}
	if parent == "" || !filepath.IsAbs(parent) {
		return DeliveryReceipt{}, errors.New("请选择保存清单的文件夹")
	}
	d, e := c.prepareDelivery(id, cancel)
	if e != nil {
		return DeliveryReceipt{}, e
	}
	if d.Review.Version != version {
		return DeliveryReceipt{}, errDeliveryStale
	}
	f, e := os.CreateTemp(parent, ".doctrans-delivery-*")
	if e != nil {
		return DeliveryReceipt{}, errors.New("无法创建临时清单，请检查保存位置")
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	defer f.Close()
	if e = deliveryCSV(f, d, includePaths, cancel); e != nil {
		return DeliveryReceipt{}, e
	}
	if e = f.Sync(); e != nil {
		return DeliveryReceipt{}, errors.New("无法完整保存临时清单")
	}
	if e = f.Close(); e != nil {
		return DeliveryReceipt{}, errors.New("无法完整关闭临时清单")
	}
	if deliveryCancelled(cancel) {
		return DeliveryReceipt{}, ErrDeliveryCancelled
	}
	// Lock only the short publish boundary, not the file inspection or CSV
	// writing. A retry/delete racing the export must invalidate its task revision.
	c.mu.Lock()
	defer c.mu.Unlock()
	fresh, e := c.deliveryTaskLocked(id)
	if e != nil || deliveryTaskRevision(fresh) != d.Revision {
		return DeliveryReceipt{}, errDeliveryStale
	}
	if deliveryCancelled(cancel) {
		return DeliveryReceipt{}, ErrDeliveryCancelled
	}
	preferred := filepath.Join(parent, "DocTrans-交付清单-"+time.Now().Format("20060102-150405")+".csv")
	dest, e := publishAvailable(tmp, preferred)
	if e != nil {
		return DeliveryReceipt{}, errors.New("无法独立发布清单；原件和已有产物未改动")
	}
	return DeliveryReceipt{Path: dest, Rows: len(d.Rows), Review: d.Review}, nil
}
