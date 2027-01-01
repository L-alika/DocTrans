package main

import (
	"doctrans/desktop/internal/core"
	"errors"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

var textReviewExports sync.Map // *App -> one token-scoped request.
type activeTextReviewExport struct {
	token   string
	request *core.TextReviewExportRequest
}

func (a *App) ReviewTextPage(id, page int, version string) (core.TextReviewPage, error) {
	if !a.busy.CompareAndSwap(false, true) {
		return core.TextReviewPage{}, errors.New("已有操作运行中，请稍后重试")
	}
	defer a.busy.Store(false)
	return a.queue.ReviewTextPage(id, page, version)
}
func (a *App) CopyTextReview(id, page int, version string) error {
	if version == "" {
		return errors.New("请先查看此页文字")
	}
	if !a.busy.CompareAndSwap(false, true) {
		return errors.New("已有操作运行中，请稍后重试")
	}
	defer a.busy.Store(false)
	r, e := a.queue.ReviewTextPage(id, page, version)
	if e != nil {
		return e
	}
	if r.Status != "text" {
		return errors.New("此页没有完整可复制的文字")
	}
	return runtime.ClipboardSetText(a.ctx, r.Text)
}
func (a *App) ExportTextReview(id, page int, version, token string) (core.TextReviewResult, error) {
	if version == "" || token == "" || len(token) > 128 || page < 0 {
		return core.TextReviewResult{}, errors.New("请先查看文字层并明确选择导出范围")
	}
	if e := core.RequireFeature(a.dir, "convert"); e != nil {
		return core.TextReviewResult{}, e
	}
	if !a.busy.CompareAndSwap(false, true) {
		return core.TextReviewResult{}, errors.New("已有操作运行中，请稍后重试")
	}
	defer a.busy.Store(false)
	request := &core.TextReviewExportRequest{}
	active := activeTextReviewExport{token, request}
	textReviewExports.Store(a, active)
	defer textReviewExports.Delete(a)
	dir, e := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择新建 UTF-8 TXT 的保存位置（不覆盖原件）", CanCreateDirectories: true})
	if e != nil {
		return core.TextReviewResult{}, e
	}
	if dir == "" {
		return core.TextReviewResult{Cancelled: true}, nil
	}
	return a.queue.ExportTextReview(id, version, page, dir, request, func(done, total int) {
		runtime.EventsEmit(a.ctx, "text-review-step", map[string]any{"Token": token, "Done": done, "Total": total})
	})
}
func (a *App) CancelTextReviewExport(token string) bool {
	x, ok := textReviewExports.Load(a)
	if !ok {
		return false
	}
	v := x.(activeTextReviewExport)
	return v.token == token && v.request.Cancel()
}
