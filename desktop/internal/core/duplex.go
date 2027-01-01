package core

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const duplexBytes int64 = 128 << 20
const duplexLifetime = 10 * time.Minute

type DuplexSide struct {
	Path  string
	Pages int
}
type DuplexReview struct {
	Token   string
	Sources [2]DuplexSide
}
type DuplexRequest struct {
	Front                  int    // source number, 1 or 2
	BackOrder              string // same or reverse; no inferred default
	ConfirmTail, Confirmed bool
}
type duplexInput struct {
	row      File
	file     *os.File
	stat     os.FileInfo
	id, hash string
	data     []byte
}
type duplexStamp struct {
	row      File
	stat     os.FileInfo
	id, hash string
}
type duplexSession struct {
	batch  int
	review DuplexReview
	until  time.Time
	input  [2]duplexStamp
}
type DuplexSessions struct {
	mu      sync.Mutex
	current *duplexSession
}

func readDuplex(row File) (in *duplexInput, err error) {
	if row.Size < 1 || row.Size > duplexBytes || !strings.EqualFold(filepath.Ext(row.Path), ".pdf") {
		return nil, errors.New("请选择普通 PDF；两份合计不能超过 128 MB")
	}
	f, id, e := openWatchFile(row.Path)
	if e != nil {
		return nil, e
	}
	defer func() {
		if err != nil {
			f.Close()
		}
	}()
	st, e := f.Stat()
	if e != nil || st.Size() != row.Size {
		return nil, errors.New("原件大小变化，请重新扫描")
	}
	data, e := io.ReadAll(io.LimitReader(f, row.Size+1))
	if e != nil || int64(len(data)) != row.Size {
		return nil, errors.New("无法完整读取 PDF")
	}
	i := &duplexInput{row: row, file: f, stat: st, id: id, hash: fmt.Sprintf("%x", sha256.Sum256(data)), data: data}
	if e = i.verify(); e != nil {
		return nil, e
	}
	return i, nil
}
func (i *duplexInput) verify() error {
	valid := func() bool {
		st, e := i.file.Stat()
		current, e2 := os.Lstat(i.row.Path)
		return e == nil && e2 == nil && os.SameFile(i.stat, current) && st.Size() == i.stat.Size() && st.ModTime().Equal(i.stat.ModTime())
	}
	if !valid() {
		return errors.New("原件身份或内容已变化，请重新扫描")
	}
	if _, e := i.file.Seek(0, io.SeekStart); e != nil {
		return e
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(i.file, i.row.Size+1))
	if e != nil || n != i.row.Size || hex.EncodeToString(h.Sum(nil)) != i.hash || !valid() {
		return errors.New("原件内容已变化，请重新扫描")
	}
	return nil
}
func (i *duplexInput) stamp() duplexStamp { return duplexStamp{i.row, i.stat, i.id, i.hash} }
func (i *duplexInput) matches(st duplexStamp) bool {
	return i.row.Path == st.row.Path && i.id == st.id && os.SameFile(i.stat, st.stat) && i.hash == st.hash && i.stat.ModTime().Equal(st.stat.ModTime())
}
func readDuplexPair(q *Queue, id int) (pair [2]*duplexInput, err error) {
	rows, e := q.Inputs(id)
	if e != nil || len(rows) != 2 {
		return pair, errors.New("正反面合并需要恰好两份 PDF")
	}
	if rows[0].Size < 1 || rows[1].Size < 1 || rows[0].Size > duplexBytes || rows[1].Size > duplexBytes-rows[0].Size {
		return pair, errors.New("两份 PDF 合计不得超过 128 MB")
	}
	defer func() {
		if err != nil {
			closeDuplexPair(pair)
		}
	}()
	for n := range pair {
		item, e := readDuplex(rows[n])
		if e != nil {
			return pair, fmt.Errorf("第 %d 份：%w", n+1, e)
		}
		pair[n] = item
	}
	if os.SameFile(pair[0].stat, pair[1].stat) {
		return pair, errors.New("正反面不能选择同一文件或其硬链接")
	}
	return pair, nil
}
func closeDuplexPair(pair [2]*duplexInput) {
	for _, v := range pair {
		if v != nil {
			v.file.Close()
		}
	}
}
func (d *DuplexSessions) Inspect(q *Queue, id int) (review DuplexReview, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.current = nil
	defer func() {
		if recover() != nil {
			review = DuplexReview{}
			err = errors.New("PDF 预检失败，请检查原件")
		}
	}()
	pair, e := readDuplexPair(q, id)
	if e != nil {
		return review, e
	}
	defer closeDuplexPair(pair)
	var s duplexSession
	for i, v := range pair {
		c, e := duplexContext(v.data)
		if e != nil {
			return review, fmt.Errorf("第 %d 份：%w", i+1, e)
		}
		if _, e = duplexProofs(c); e != nil {
			return review, fmt.Errorf("第 %d 份：%w", i+1, e)
		}
		if e = v.verify(); e != nil {
			return review, e
		}
		s.review.Sources[i] = DuplexSide{Path: v.row.Path, Pages: c.PageCount}
		s.input[i] = v.stamp()
	}
	key := make([]byte, 32)
	if _, e = rand.Read(key); e != nil {
		return review, e
	}
	s.batch = id
	s.until = time.Now().Add(duplexLifetime)
	s.review.Token = hex.EncodeToString(key)
	d.current = &s
	return s.review, nil
}
func (d *DuplexSessions) Close(token string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.current != nil && d.current.review.Token == token {
		d.current = nil
	}
}
func (d *DuplexSessions) authorized(id int, token string) (*duplexSession, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.authorizedLocked(id, token)
}
func (d *DuplexSessions) authorizedLocked(id int, token string) (*duplexSession, error) {
	if d.current != nil && !time.Now().Before(d.current.until) {
		d.current = nil
	}
	if d.current == nil || id != d.current.batch || token != d.current.review.Token {
		return nil, errors.New("正反面预检已失效，请重新打开")
	}
	return d.current, nil
}

// Only the existing embedded asset server exposes this route. A random
// current preflight token, exact batch and original side are mandatory.
func (d *DuplexSessions) AssetHandler(q *Queue, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/duplex-preview/") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/duplex-preview/"), "/")
		if r.Method != "GET" || r.URL.RawQuery != "" || len(parts) != 2 || (parts[1] != "1" && parts[1] != "2") {
			http.NotFound(w, r)
			return
		}
		id, e := strconv.Atoi(parts[0])
		if e != nil || id < 1 || strconv.Itoa(id) != parts[0] {
			http.NotFound(w, r)
			return
		}
		token := r.Header.Get("X-Duplex-Token")
		s, e := d.authorized(id, token)
		if e != nil {
			http.NotFound(w, r)
			return
		}
		n, _ := strconv.Atoi(parts[1])
		rows, e := q.Inputs(id)
		if e != nil || len(rows) != 2 || rows[0].Path != s.input[0].row.Path || rows[1].Path != s.input[1].row.Path {
			d.Close(token)
			http.Error(w, "文件清单已变化，请重新预检", http.StatusConflict)
			return
		}
		item, e := readDuplex(rows[n-1])
		if e != nil {
			d.Close(token)
			http.Error(w, "原件已变化，请重新预检", http.StatusConflict)
			return
		}
		defer item.file.Close()
		if !item.matches(s.input[n-1]) {
			d.Close(token)
			http.Error(w, "原件已变化，请重新预检", http.StatusConflict)
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if cur, e := d.authorizedLocked(id, token); e != nil || cur != s {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Document", item.hash)
		_, _ = w.Write(item.data)
	})
}
func duplexOrder(front, back int, order string, tail bool) ([]int, error) {
	if front+back > duplexLimit {
		return nil, errors.New("两份 PDF 合计暂支持 1000 页以内")
	}
	if front < 1 || back < 1 || front > duplexLimit || back > duplexLimit ||
		(front != back && front != back+1) {
		return nil, errors.New("页数不匹配：仅允许正反面相等，或正面恰好多 1 页（末张没有反面）")
	}
	if order != "same" && order != "reverse" {
		return nil, errors.New("必须明确选择反面页序")
	}
	if front == back+1 && !tail {
		return nil, errors.New("请明确确认末张只有正面")
	}
	if front == back && tail {
		return nil, errors.New("页数相等，不需要尾页确认")
	}
	pages := make([]int, 0, front+back)
	for i := 1; i <= front; i++ {
		pages = append(pages, i)
		if i <= back {
			n := i
			if order == "reverse" {
				n = back + 1 - i
			}
			pages = append(pages, front+n)
		}
	}
	return pages, nil
}
func validateDuplexRequest(s *duplexSession, req DuplexRequest) ([]int, error) {
	if !req.Confirmed || req.Front < 1 || req.Front > 2 {
		return nil, errors.New("必须确认正面来源和预览页序")
	}
	return duplexOrder(s.review.Sources[req.Front-1].Pages, s.review.Sources[2-req.Front].Pages, req.BackOrder, req.ConfirmTail)
}

// Ready validates the bound review and explicit selections before opening the
// native directory picker. Export repeats this and checks original bytes.
func (d *DuplexSessions) Ready(id int, token string, req DuplexRequest) error {
	s, e := d.authorized(id, token)
	if e != nil {
		return e
	}
	_, e = validateDuplexRequest(s, req)
	return e
}
func (d *DuplexSessions) Export(q *Queue, id int, token string, req DuplexRequest, parent string) (res Result, err error) {
	defer func() {
		if recover() != nil {
			res = Result{}
			err = errors.New("交错合并失败，请核对 PDF 文件；原件未改动")
		}
	}()
	s, e := d.authorized(id, token)
	if e != nil {
		return res, e
	}
	order, e := validateDuplexRequest(s, req)
	if e != nil {
		return res, e
	}
	f, b := req.Front-1, 2-req.Front
	pair, e := readDuplexPair(q, id)
	if e != nil {
		d.Close(token)
		return res, e
	}
	defer closeDuplexPair(pair)
	for n, v := range pair {
		if !v.matches(s.input[n]) {
			d.Close(token)
			return res, errors.New("原件身份、顺序或内容已变化，请重新预检")
		}
	}
	front, e := duplexContext(pair[f].data)
	if e != nil {
		return res, e
	}
	back, e := duplexContext(pair[b].data)
	if e != nil {
		return res, e
	}
	fp, e := duplexProofs(front)
	if e != nil {
		return res, e
	}
	bp, e := duplexProofs(back)
	if e != nil {
		return res, e
	}
	both := append(fp, bp...)
	expect := make([]string, len(order))
	for i, n := range order {
		expect[i] = both[n-1]
	}
	dir, e := os.MkdirTemp(parent, "DocTrans-")
	if e != nil {
		return res, e
	}
	defer func() {
		if res.Dir == "" {
			_ = os.Remove(dir)
		}
	}()
	tmp, e := os.CreateTemp(dir, ".doctrans-duplex-*")
	if e != nil {
		return res, e
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if e = writeDuplex(front, back, order, tmp); e != nil {
		return res, e
	}
	if e = tmp.Sync(); e != nil {
		return res, e
	}
	if e = tmp.Close(); e != nil {
		return res, e
	}
	stat, e := os.Stat(tmp.Name())
	if e != nil || stat.Size() < 1 || stat.Size() > duplexBytes*2 {
		return res, errors.New("输出文件无效或超过核验大小上限")
	}
	data, e := os.ReadFile(tmp.Name())
	if e != nil {
		return res, e
	}
	out, e := duplexContext(data)
	if e != nil {
		return res, fmt.Errorf("合并结果无法重新验证：%w", e)
	}
	actual, e := duplexProofs(out)
	if e != nil || !slices.Equal(actual, expect) {
		return res, errors.New("输出页面顺序、边界或资源与预览不一致，未保存文件")
	}
	for _, v := range pair {
		if e = v.verify(); e != nil {
			d.Close(token)
			return res, e
		}
	}
	if latest, e := q.Inputs(id); e != nil || len(latest) != 2 || latest[0].Path != s.input[0].row.Path || latest[1].Path != s.input[1].row.Path {
		d.Close(token)
		return res, errors.New("文件清单已变化，请重新预检")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if cur, e := d.authorizedLocked(id, token); e != nil || cur != s {
		return res, errors.New("预检已失效，未发布文件")
	}
	if e = publishNew(tmp.Name(), filepath.Join(dir, "duplex.pdf")); e != nil {
		return res, fmt.Errorf("保存失败，未覆盖已有文件：%w", e)
	}
	return Result{Dir: dir, Pages: len(order), Bytes: int64(len(data))}, nil
}
