package main

import (
	"context"
	"doctrans/desktop/internal/core"
	"errors"
	"os"
	"sync"
)

type componentCheckRequest struct {
	token  string
	cancel context.CancelFunc
}

var componentChecks sync.Map // *App -> an explicitly requested, token-scoped check.
func (a *App) RuntimeDiagnostics(probe bool, token string) (core.RuntimeDiagnostics, error) {
	exe, err := os.Executable()
	if err != nil {
		return core.RuntimeDiagnostics{}, err
	}
	if !probe {
		return core.DiagnoseRuntime(context.Background(), exe, requireFixedWebView2 == "yes", false), nil
	}
	if token == "" || len(token) > 128 {
		return core.RuntimeDiagnostics{}, errors.New("自检请求标识无效")
	}
	if !a.busy.CompareAndSwap(false, true) {
		return core.RuntimeDiagnostics{}, errors.New("已有操作运行中，请稍后自检")
	}
	defer a.busy.Store(false)
	if a.center != nil {
		for _, task := range a.center.List() {
			if task.Status == "running" || task.Status == "queued" {
				return core.RuntimeDiagnostics{}, errors.New("任务中心有运行中或等待的任务，请在完成或暂停后运行组件自检")
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	componentChecks.Store(a, componentCheckRequest{token, cancel})
	defer componentChecks.Delete(a)
	return core.DiagnoseRuntime(ctx, exe, requireFixedWebView2 == "yes", true), nil
}
func (a *App) CancelRuntimeDiagnostics(token string) bool {
	r, ok := componentChecks.Load(a)
	if !ok {
		return false
	}
	x := r.(componentCheckRequest)
	if x.token != token {
		return false
	}
	x.cancel()
	return true
}
