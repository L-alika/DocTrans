package core

import (
	"errors"
	"strings"
	"sync/atomic"
)

// One request, one cancel capability. It is intentionally independent of
// the application's generic conversion cancel flag.
type PDFCompareRequest struct {
	token string
	stop  atomic.Bool
}

func NewPDFCompareRequest(token string) (*PDFCompareRequest, error) {
	if len(token) != 32 || strings.IndexFunc(token, func(r rune) bool { return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') }) >= 0 {
		return nil, errors.New("视觉对比请求无效，请重试")
	}
	return &PDFCompareRequest{token: token}, nil
}
func (r *PDFCompareRequest) Cancel(token string) bool {
	if r == nil || r.token != token {
		return false
	}
	r.stop.Store(true)
	return true
}
func (r *PDFCompareRequest) Cancelled() bool { return r != nil && r.stop.Load() }
