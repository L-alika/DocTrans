package main

import (
	"doctrans/desktop/internal/core"
	"errors"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) InspectDuplex(id int) (core.DuplexReview, error) { return a.duplex.Inspect(a.queue, id) }
func (a *App) CloseDuplex(token string)                        { a.duplex.Close(token) }
func (a *App) ExportDuplex(id int, token string, request core.DuplexRequest) (core.Result, error) {
	if err := core.RequireFeature(a.dir, "convert"); err != nil {
		return core.Result{}, err
	}
	if !a.busy.CompareAndSwap(false, true) {
		return core.Result{}, errors.New("请等待当前操作完成")
	}
	defer a.busy.Store(false)
	if err := a.duplex.Ready(id, token, request); err != nil {
		return core.Result{}, err
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择正反面合并的保存位置（新建结果文件夹）", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return core.Result{}, err
	}
	return a.duplex.Export(a.queue, id, token, request, dir)
}
