package main

import (
	"doctrans/desktop/internal/core"
	"errors"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) PageNumberInfo(id int) (core.PageNumberInfo, error) {
	return a.queue.PageNumberInfo(id)
}
func (a *App) NumberPages(id int, version string, options core.PageNumberOptions) (core.NumberedPDFResult, error) {
	if err := core.RequireFeature(a.dir, "convert"); err != nil {
		return core.NumberedPDFResult{}, err
	}
	if !a.busy.CompareAndSwap(false, true) {
		return core.NumberedPDFResult{}, errors.New("请等待当前操作完成")
	}
	defer a.busy.Store(false)
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择新 PDF 保存位置（保留原件）", CanCreateDirectories: true})
	if dir == "" || err != nil {
		return core.NumberedPDFResult{}, err
	}
	return a.queue.NumberPages(id, version, options, dir)
}
