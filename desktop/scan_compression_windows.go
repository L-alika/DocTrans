package main

import (
	"doctrans/desktop/internal/core"
	"encoding/hex"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Only active scan-compression work is registered. Neither generic
// conversion cancel nor visual-comparison cancel can affect this token.
type scanCompressionRequest struct {
	token     string
	cancelled atomic.Bool
}

var scanCompressionRequests sync.Map // *App -> *scanCompressionRequest

func (a *App) beginScanCompression(token string) (*scanCompressionRequest, func(), error) {
	if len(token) != 32 {
		return nil, nil, errors.New("扫描压缩请求无效")
	}
	if _, e := hex.DecodeString(token); e != nil {
		return nil, nil, errors.New("扫描压缩请求无效")
	}
	if !a.busy.CompareAndSwap(false, true) {
		return nil, nil, errors.New("已有处理任务运行中，请稍后重试")
	}
	r := &scanCompressionRequest{token: token}
	if _, loaded := scanCompressionRequests.LoadOrStore(a, r); loaded {
		a.busy.Store(false)
		return nil, nil, errors.New("已有扫描压缩请求")
	}
	finish := func() { scanCompressionRequests.Delete(a); a.busy.Store(false) }
	return r, finish, nil
}
func (a *App) scanCompressionSource(id int) (core.File, error) {
	items, e := a.queue.Inputs(id)
	if e != nil {
		return core.File{}, e
	}
	if len(items) != 1 {
		return core.File{}, errors.New("请单独选择一份扫描 PDF")
	}
	return items[0], nil
}
func (a *App) InspectScanCompression(id int, token string) (core.ScanCompressionInfo, error) {
	r, finish, e := a.beginScanCompression(token)
	if e != nil {
		return core.ScanCompressionInfo{}, e
	}
	defer finish()
	file, e := a.scanCompressionSource(id)
	if e != nil {
		return core.ScanCompressionInfo{}, e
	}
	return core.InspectScanCompression(file, func(message string) {
		runtime.EventsEmit(a.ctx, "scan-compress-step", map[string]string{"Token": token, "Message": message})
	}, r.cancelled.Load)
}
func (a *App) CompressScanPDF(id int, version, quality, token string) (core.ScanCompressionResult, error) {
	if e := core.RequireFeature(a.dir, "convert"); e != nil {
		return core.ScanCompressionResult{}, e
	}
	if len(version) != 64 || (quality != "clear" && quality != "balanced" && quality != "compact") {
		return core.ScanCompressionResult{}, errors.New("请先核对扫描 PDF 并选择质量")
	}
	if _, e := hex.DecodeString(version); e != nil {
		return core.ScanCompressionResult{}, errors.New("扫描版本无效，请重新核对")
	}
	r, finish, e := a.beginScanCompression(token)
	if e != nil {
		return core.ScanCompressionResult{}, e
	}
	defer finish()
	file, e := a.scanCompressionSource(id)
	if e != nil {
		return core.ScanCompressionResult{}, e
	}
	if r.cancelled.Load() {
		return core.ScanCompressionResult{}, core.ErrScanCompressionCancelled
	}
	dir, e := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择有损扫描 PDF 副本的保存位置（原件不变）", CanCreateDirectories: true})
	if e != nil {
		return core.ScanCompressionResult{}, e
	}
	if dir == "" || r.cancelled.Load() {
		return core.ScanCompressionResult{Cancelled: true}, nil
	}
	return core.CompressScanPDF(file, version, quality, dir, func(message string) {
		runtime.EventsEmit(a.ctx, "scan-compress-step", map[string]string{"Token": token, "Message": message})
	}, r.cancelled.Load)
}
func (a *App) CancelScanCompression(token string) bool {
	if v, ok := scanCompressionRequests.Load(a); ok {
		r := v.(*scanCompressionRequest)
		if r.token == token {
			r.cancelled.Store(true)
			return true
		}
	}
	return false
}
