package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const legacyTaskArchive = "legacy-task-history.json"
const legacyTaskSource = "legacy-history"

// Legacy BatchTaskService persisted a JSON array. Keep its full original
// bytes; project only display fields, never Java conversion instructions.
type javaHistoryTask struct {
	ID, Name, Status, OutputDir string
	CreatedAt, UpdatedAt        int64
	Files                       []struct {
		Path, Name, Status, Error, OutputPath string
		Attempts                              int
		StartedAt, FinishedAt                 int64
	}
}

func historyTime(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04:05")
}
func historyID(id string) string { return "legacy:" + id }
func parseLegacyHistory(data []byte) ([]*BatchTask, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return nil, errors.New("旧版任务文件为空或损坏")
	}
	var tasks []*BatchTask
	if data[0] == '[' {
		var rows []javaHistoryTask
		if err := json.Unmarshal(data, &rows); err != nil {
			return nil, fmt.Errorf("旧版任务数组无法解析：%w", err)
		}
		for _, r := range rows {
			t := &BatchTask{ID: r.ID, Name: r.Name, Status: r.Status, OutputDir: r.OutputDir, CreatedAt: historyTime(r.CreatedAt), UpdatedAt: historyTime(r.UpdatedAt)}
			for _, v := range r.Files {
				st := "pending"
				switch strings.ToUpper(v.Status) {
				case "SUCCESS":
					st = "done"
				case "FAILED":
					st = "failed"
				case "RUNNING":
					st = "running"
				}
				t.Items = append(t.Items, BatchItem{Path: v.Path, Name: v.Name, Status: st, Error: v.Error, OutputPath: v.OutputPath, Attempts: v.Attempts, StartedAt: historyTime(v.StartedAt), FinishedAt: historyTime(v.FinishedAt)})
			}
			tasks = append(tasks, t)
		}
	} else if data[0] == '{' {
		var st taskStore
		if err := json.Unmarshal(data, &st); err != nil || st.Version != 1 {
			return nil, errors.New("未知的任务记录版本；未导入、未改动原文件")
		}
		tasks = st.Tasks
	} else {
		return nil, errors.New("无法识别旧版任务文件，未覆盖任何记录")
	}
	seen := map[string]bool{}
	for i, t := range tasks {
		if t == nil || strings.TrimSpace(t.ID) == "" || seen[t.ID] {
			return nil, fmt.Errorf("第 %d 条旧记录标识缺失或重复；整份历史未导入", i+1)
		}
		seen[t.ID] = true
		t.ID = historyID(t.ID)
		t.Source = legacyTaskSource
		t.Message = "旧版记录（只读），原状态：" + t.Status + "。不会自动续跑或写入旧文件。"
		t.Status = "archived"
		t.Spec = BatchSpec{}
		for i := range t.Items {
			t.Items[i].WatchSnapshot = ""
		}
		t.recount()
	}
	return tasks, nil
}

func readLegacyFile(path string) ([]*BatchTask, error) {
	data, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return parseLegacyHistory(data)
}
func (c *TaskCenter) ReloadLegacyHistory() error {
	records, e := readLegacyFile(filepath.Join(c.dir, legacyTaskArchive))
	if e != nil {
		return e
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.history = records
	return nil
}
func (c *TaskCenter) historyByID(id string) *BatchTask {
	for _, set := range [][]*BatchTask{c.history, c.misplacedHistory} {
		for _, t := range set {
			if t.ID == id {
				return t
			}
		}
	}
	return nil
}

func importTaskHistory(src, dest string, dry bool) MigrationEntry {
	row := MigrationEntry{Source: src, Dest: dest}
	fail := func(e error) MigrationEntry { row.Action = "error"; row.Note = e.Error(); return row }
	data, e := os.ReadFile(src)
	if e != nil {
		return fail(e)
	}
	row.Bytes = int64(len(data))
	rows, e := parseLegacyHistory(data)
	if e != nil {
		return fail(e)
	}
	if existing, e := os.ReadFile(dest); e == nil {
		if bytes.Equal(existing, data) {
			row.Action = "skipped-same"
			row.Note = "相同历史已导入"
		} else {
			row.Action = "skipped-exists"
			row.Note = "已有另一份只读历史，未覆盖"
		}
		return row
	} else if !os.IsNotExist(e) {
		return fail(e)
	}
	row.Note = fmt.Sprintf("%d 条记录，以只读历史保留；不覆盖当前任务、不自动重跑", len(rows))
	row.Action = "would-copy"
	if dry {
		return row
	}
	if e = os.MkdirAll(filepath.Dir(dest), 0700); e != nil {
		return fail(e)
	}
	dir, e := os.MkdirTemp(filepath.Dir(dest), ".doctrans-history-*")
	if e != nil {
		return fail(e)
	}
	defer os.RemoveAll(dir)
	staged := filepath.Join(dir, legacyTaskArchive)
	tmp, e := stageProduct(dir, bytes.NewReader(data))
	if e != nil {
		return fail(e)
	}
	if e = publishNew(tmp, staged); e != nil {
		return fail(e)
	}
	c, e := NewTaskCenter(dir)
	if e != nil {
		return fail(e)
	}
	e = c.ReloadLegacyHistory()
	loaded := c.List()
	c.Close()
	if e != nil || len(loaded) != len(rows) {
		return fail(errors.New("只读历史通过真实任务中心重开校验失败，未写入新目录"))
	}
	disk, e := os.ReadFile(staged)
	if e != nil || !bytes.Equal(disk, data) {
		return fail(errors.New("暂存副本不一致，已撤销本项"))
	}
	if e = publishNew(staged, dest); e != nil {
		if errors.Is(e, os.ErrExist) {
			row.Action = "skipped-exists"
			row.Note = "目标出现新历史，未覆盖"
			return row
		}
		return fail(e)
	}
	row.Action = "copied"
	return row
}
