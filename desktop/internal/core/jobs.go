package core

import (
	"errors"
	"maps"
	"slices"
	"sync"
)

type State struct {
	ID                           int
	Name, Status, LastError      string
	Count, Skipped, Errors, Hits int
	Bytes                        int64
	ByKind                       map[string]int
}
type Job struct {
	mu    sync.Mutex
	cond  *sync.Cond
	state State
	files []File
}

func (j *Job) ready() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	for j.state.Status == "paused" {
		j.cond.Wait()
	}
	return j.state.Status != "cancelled"
}
func (j *Job) skip(path string, failed bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if failed {
		j.state.Errors++
		j.state.LastError = path
	} else {
		j.state.Skipped++
	}
}
func (j *Job) snapshot() State {
	j.mu.Lock()
	defer j.mu.Unlock()
	v := j.state
	v.ByKind = maps.Clone(v.ByKind)
	return v
}
func (j *Job) control(action string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	status := j.state.Status
	switch {
	case action == "pause" && status == "running":
		j.state.Status = "paused"
	case action == "resume" && status == "paused":
		j.state.Status = "running"
	case action == "cancel" && (status == "running" || status == "paused" || status == "queued"):
		j.state.Status = "cancelled"
	default:
		return errors.New("任务状态已变化")
	}
	j.cond.Broadcast()
	return nil
}

type Queue struct {
	mu      sync.Mutex
	next    int
	jobs    []*Job
	pending chan func()
	closed  bool
}

func NewQueue() *Queue {
	q := &Queue{pending: make(chan func(), 12)}
	go func() {
		for run := range q.pending {
			run()
		}
	}()
	return q
}
func (q *Queue) Submit(name string, work func(*Job)) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return 0, errors.New("队列已关闭")
	}
	if len(q.jobs) >= 12 || len(q.pending) == cap(q.pending) {
		return 0, errors.New("请先清理已结束的任务或等待队列空闲")
	}
	q.next++
	j := &Job{state: State{ID: q.next, Name: name, Status: "queued", ByKind: map[string]int{}}}
	j.cond = sync.NewCond(&j.mu)
	q.jobs = append(q.jobs, j)
	q.pending <- func() {
		j.mu.Lock()
		if j.state.Status == "cancelled" {
			j.mu.Unlock()
			return
		}
		j.state.Status = "running"
		j.mu.Unlock()
		work(j)
		j.mu.Lock()
		if j.state.Status != "cancelled" {
			j.state.Status = "done"
		}
		j.mu.Unlock()
	}
	return q.next, nil
}
func (q *Queue) States() []State {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := make([]State, 0, len(q.jobs))
	for _, j := range q.jobs {
		out = append(out, j.snapshot())
	}
	return out
}
func (q *Queue) Control(id int, action string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, j := range q.jobs {
		if j.state.ID != id {
			continue
		}
		if action == "remove" {
			s := j.snapshot().Status
			if s != "done" && s != "cancelled" {
				return errors.New("请先终止任务")
			}
			q.jobs = slices.Delete(q.jobs, i, i+1)
			return nil
		}
		return j.control(action)
	}
	return errors.New("任务不存在")
}
func (q *Queue) Page(id, offset int) []File {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		if j.state.ID == id {
			j.mu.Lock()
			defer j.mu.Unlock()
			if offset >= 0 && offset < len(j.files) {
				return slices.Clone(j.files[offset:min(offset+100, len(j.files))])
			}
		}
	}
	return []File{}
}
func (q *Queue) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.closed = true
	for _, j := range q.jobs {
		j.control("cancel")
	}
	close(q.pending)
}

// Inputs returns a stable copy in the order displayed by the desktop.
func (q *Queue) Inputs(id int) ([]File, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		if j.state.ID != id {
			continue
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		if j.state.Status != "done" || len(j.files) == 0 {
			break
		}
		return slices.Clone(j.files), nil
	}
	return nil, errors.New("请先完成文件扫描")
}

func (q *Queue) Move(id, index, delta int) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		if j.state.ID != id {
			continue
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		if j.state.Status != "done" || index < 0 || index >= len(j.files) || (delta != 1 && delta != -1) || index+delta < 0 || index+delta >= len(j.files) {
			break
		}
		j.files[index], j.files[index+delta] = j.files[index+delta], j.files[index]
		return nil
	}
	return errors.New("无法调整此项顺序")
}
