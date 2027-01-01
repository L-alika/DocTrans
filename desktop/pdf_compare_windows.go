package main

import (
	"doctrans/desktop/internal/core"
	"errors"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Only an active visual-comparison request is held here. No source paths,
// PDF snapshots or previews live beyond the operation; generic cancel
// methods cannot accidentally cancel another comparison or conversion.
var comparisonRequests sync.Map // *App -> *core.PDFCompareRequest
func (a *App) beginPDFCompare(token string) (*core.PDFCompareRequest, func(), error) {
	request, err := core.NewPDFCompareRequest(token)
	if err != nil {
		return nil, nil, err
	}
	if !a.busy.CompareAndSwap(false, true) {
		return nil, nil, errors.New("已有处理任务运行中，请稍后重试")
	}
	if _, loaded := comparisonRequests.LoadOrStore(a, request); loaded {
		a.busy.Store(false)
		return nil, nil, errors.New("已有视觉对比请求")
	}
	finish := func() { comparisonRequests.Delete(a); a.busy.Store(false) }
	return request, finish, nil
}
func (a *App) RunPDFComparison(id, start int, expected, token string) (core.PDFCompareReport, error) {
	request, finish, err := a.beginPDFCompare(token)
	if err != nil {
		return core.PDFCompareReport{}, err
	}
	defer finish()
	items, err := a.queue.Inputs(id)
	if err != nil {
		return core.PDFCompareReport{}, err
	}
	return core.ComparePDFSegment(items, start, expected, func(position, total int) {
		runtime.EventsEmit(a.ctx, "pdf-compare-step", map[string]any{"Token": token, "Position": position, "Total": total})
	}, request.Cancelled)
}
func (a *App) PreviewPDFComparison(id, position int, version, token string) (core.PDFComparePreview, error) {
	request, finish, err := a.beginPDFCompare(token)
	if err != nil {
		return core.PDFComparePreview{}, err
	}
	defer finish()
	items, err := a.queue.Inputs(id)
	if err != nil {
		return core.PDFComparePreview{}, err
	}
	return core.PDFComparisonPage(items, version, position, request.Cancelled)
}
func (a *App) CancelPDFComparison(token string) bool {
	if current, ok := comparisonRequests.Load(a); ok {
		return current.(*core.PDFCompareRequest).Cancel(token)
	}
	return false
}
