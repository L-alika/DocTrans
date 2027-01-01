package main

import (
	"doctrans/desktop/internal/core"
	"encoding/hex"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type deliveryRequest struct {
	token     string
	cancelled atomic.Bool
}

var deliveryRequests sync.Map // *App -> *deliveryRequest

func (a *App) beginDeliveryRequest(token string) (*deliveryRequest, func(), error) {
	if len(token) != 32 {
		return nil, nil, errors.New("交付核对请求无效")
	}
	if _, e := hex.DecodeString(token); e != nil {
		return nil, nil, errors.New("交付核对请求无效")
	}
	if a.center == nil {
		if a.centerErr != nil {
			return nil, nil, a.centerErr
		}
		return nil, nil, errors.New("任务中心尚未就绪")
	}
	finish, e := a.beginExitSensitive()
	if e != nil {
		return nil, nil, e
	}
	r := &deliveryRequest{token: token}
	if _, loaded := deliveryRequests.LoadOrStore(a, r); loaded {
		finish()
		return nil, nil, errors.New("已有交付清单操作，请等待")
	}
	return r, func() { deliveryRequests.Delete(a); finish() }, nil
}
func (a *App) ReviewBatchDelivery(id, token string) (core.DeliveryReview, error) {
	r, finish, e := a.beginDeliveryRequest(token)
	if e != nil {
		return core.DeliveryReview{}, e
	}
	defer finish()
	return a.center.ReviewBatchDelivery(id, r.cancelled.Load)
}
func (a *App) ExportBatchDelivery(id, version string, includePaths bool, token string) (core.DeliveryReceipt, error) {
	r, finish, e := a.beginDeliveryRequest(token)
	if e != nil {
		return core.DeliveryReceipt{}, e
	}
	defer finish()
	if len(version) != 64 {
		return core.DeliveryReceipt{}, errors.New("请先核对交付清单")
	}
	if _, e = hex.DecodeString(version); e != nil {
		return core.DeliveryReceipt{}, errors.New("核对版本无效")
	}
	if r.cancelled.Load() {
		return core.DeliveryReceipt{Cancelled: true}, nil
	}
	dir, e := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择交付清单保存位置（新 CSV 文件）", CanCreateDirectories: true})
	if e != nil {
		return core.DeliveryReceipt{}, e
	}
	if dir == "" || r.cancelled.Load() {
		return core.DeliveryReceipt{Cancelled: true}, nil
	}
	return a.center.ExportBatchDelivery(id, version, dir, includePaths, r.cancelled.Load)
}
func (a *App) CancelBatchDelivery(token string) bool {
	if value, ok := deliveryRequests.Load(a); ok {
		r := value.(*deliveryRequest)
		if r.token == token {
			r.cancelled.Store(true)
			return true
		}
	}
	return false
}
