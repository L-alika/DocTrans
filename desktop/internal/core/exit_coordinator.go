package core

import (
	"context"
	"errors"
	"sync"
)

// ErrExitBusy means the window must remain open. A pending close never
// releases the data-directory lease or pretends an unfinished worker exited.
var ErrExitBusy = errors.New("当前文件或后台任务尚未安全结束，本次不能关闭")
var errExitDraining = errors.New("正在安全收尾后台任务，请等暂停完成后再继续或新建任务")

// ExitCoordinator retains a single close attempt across timeouts. The caller
// retains the app and kernel data lease until TryClose succeeds. OCR's
// deferred Close waits for its exact child; Office and in-process PDF complete
// the current atomic operation. ContinueUsing only reopens submission after
// every worker has actually drained. Remaining files stay paused.
type ExitCoordinator struct {
	center  *TaskCenter
	watch   *WatchService
	index   *FulltextIndex
	request sync.Mutex
	mu      sync.Mutex
	attempt *exitAttempt
}
type exitAttempt struct {
	done          chan struct{}
	err           error
	continueUsing bool
	wasPolling    bool
}

func NewExitCoordinator(center *TaskCenter, watch *WatchService, index *FulltextIndex) *ExitCoordinator {
	return &ExitCoordinator{center: center, watch: watch, index: index}
}
func (e *ExitCoordinator) TryClose(ctx context.Context) error {
	if !e.request.TryLock() {
		return ErrExitBusy
	}
	defer e.request.Unlock()
	e.mu.Lock()
	a := e.attempt
	if a == nil {
		a = &exitAttempt{done: make(chan struct{})}
		e.attempt = a
		go e.drain(a)
	}
	a.continueUsing = false
	e.mu.Unlock()
	select {
	case <-a.done:
		return a.err
	case <-ctx.Done():
		select {
		case <-a.done:
			return a.err
		default:
			return ErrExitBusy
		}
	}
}

// ContinueUsing cancels only the exit attempt, not a persistent document
// conversion. No new tasks can start until the same drain is complete.
func (e *ExitCoordinator) ContinueUsing() {
	e.request.Lock()
	defer e.request.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	a := e.attempt
	if a == nil {
		return
	}
	a.continueUsing = true
	select {
	case <-a.done:
		e.reopenLocked(a)
	default:
	}
}
func (e *ExitCoordinator) reopenLocked(a *exitAttempt) {
	if e.attempt != a {
		return
	}
	if e.center != nil {
		e.center.reopenAfterExit()
	}
	if e.watch != nil {
		e.watch.reopenAfterExit(a.wasPolling)
	}
	e.attempt = nil
}
func (e *ExitCoordinator) drain(a *exitAttempt) {
	// Freeze queue ownership before stopping polling. An accepted watch
	// scan may finish reconciliation but cannot launch another batch.
	var prep, task, watch, index error
	if e.center != nil {
		prep = e.center.beginExit()
	}
	if e.watch != nil {
		a.wasPolling = e.watch.beginExit()
		watch = e.watch.awaitExit()
	}
	if e.center != nil {
		task = e.center.awaitExit()
	}
	// Wait includes the task's automatic-index hook; flush last.
	if e.index != nil {
		index = e.index.Flush()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	a.err = errors.Join(prep, task, watch, index)
	close(a.done)
	if a.continueUsing {
		e.reopenLocked(a)
	}
}
func (c *TaskCenter) AcceptingTasks() bool { c.mu.Lock(); defer c.mu.Unlock(); return !c.exitFrozen }
func (c *TaskCenter) exitRequested(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	ctl := c.controls[id]
	return ctl == nil || ctl.exitAfterCurrent
}
func (c *TaskCenter) beginExit() error {
	c.mu.Lock()
	c.exitFrozen = true
	var changed []*BatchTask
	for _, t := range c.tasks {
		ctl := c.controls[t.ID]
		if ctl == nil || ctl.cancelled {
			continue
		}
		if ctl.started {
			ctl.exitAfterCurrent = true
			ctl.paused = true
		} else if t.Status != "queued" {
			continue
		}
		t.Status = "paused"
		t.Message = "正在安全收尾，当前文件完成后暂停；已完成文件保留"
		t.UpdatedAt = c.stamp()
		if !ctl.started {
			t.Message = "已安全暂停，剩余文件可继续"
		}
		changed = append(changed, t)
	}
	var err error
	if len(changed) > 0 {
		err = c.persistLocked()
	}
	c.mu.Unlock()
	for _, t := range changed {
		c.notify(t)
	}
	return err
}
func (c *TaskCenter) awaitExit() error {
	// No Add is possible while exitFrozen. Resident close/Wait, cleanup and
	// output indexing all precede wg.Done.
	c.wg.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.tasks) == 0 {
		return nil
	}
	return c.persistLocked()
}
func (c *TaskCenter) reopenAfterExit() { c.mu.Lock(); defer c.mu.Unlock(); c.exitFrozen = false }
func (w *WatchService) beginExit() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.exitFrozen = true
	polling := w.stop != nil
	if polling {
		close(w.stop)
		w.stop = nil
	}
	return polling
}
func (w *WatchService) awaitExit() error {
	// Both automatic polling and previously accepted manual scans. Never
	// take scanMu while holding w.mu (ScanNow takes them in the other order).
	w.wg.Wait()
	w.scanMu.Lock()
	defer w.scanMu.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.rules) == 0 && len(w.entries) == 0 && len(w.history) == 0 {
		return nil
	}
	return w.persistLocked()
}
func (w *WatchService) reopenAfterExit(wasPolling bool) {
	w.mu.Lock()
	w.exitFrozen = false
	w.mu.Unlock()
	if wasPolling {
		w.Start()
	}
}
