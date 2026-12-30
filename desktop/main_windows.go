package main

import (
	"context"
	"doctrans/desktop/internal/core"
	"embed"
	"encoding/base64"
	"errors"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
)

//go:embed all:dist
var bundle embed.FS

type App struct {
	images atomic.Pointer[core.Images]
	busy   atomic.Bool
	cancel atomic.Bool
	ctx    context.Context
	queue  *core.Queue
	scan   *core.Scanner
	dir    string
}

func (a *App) start(paths []string) (int, error) {
	if len(paths) == 0 || paths[0] == "" {
		return 0, nil
	}
	return a.queue.Submit(filepath.Base(paths[0]), func(j *core.Job) { a.scan.Scan(j, paths) })
}
func (a *App) Pick(folder bool) (int, error) {
	if folder {
		path, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择扫描目录"})
		if err != nil {
			return 0, err
		}
		return a.start([]string{path})
	}
	paths, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{Title: "添加文档或图片"})
	if err != nil {
		return 0, err
	}
	return a.start(paths)
}
func (a *App) Tasks() []core.State                 { return a.queue.States() }
func (a *App) Page(id, offset int) []core.File     { return a.queue.Page(id, offset) }
func (a *App) Control(id int, action string) error { return a.queue.Control(id, action) }
func (a *App) ClearCache()                         { a.scan.Clear() }
func (a *App) Settings() (core.Settings, error)    { return core.Load(a.dir) }
func (a *App) Save(v core.Settings) error          { return core.Save(a.dir, v) }
func (a *App) Move(id, index, delta int) error     { return a.queue.Move(id, index, delta) }
func (a *App) Convert(id int, op string) (core.Result, error) {
	if !a.busy.CompareAndSwap(false, true) {
		return core.Result{}, errors.New("已有处理任务运行中")
	}
	defer a.busy.Store(false)
	items, err := a.queue.Inputs(id)
	if err != nil {
		return core.Result{}, err
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择保存位置，将自动创建结果文件夹", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return core.Result{}, err
	}
	return core.Convert(items, op, dir, func(step string) { runtime.EventsEmit(a.ctx, "pdf-step", step) })
}
func (a *App) ProcessImages(id int, opts core.ImageOptions) (core.Result, error) {
	if !a.busy.CompareAndSwap(false, true) {
		return core.Result{}, errors.New("已有处理任务运行中")
	}
	defer a.busy.Store(false)
	a.cancel.Store(false)
	items, err := a.queue.Inputs(id)
	if err != nil {
		return core.Result{}, err
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择保存位置，将自动创建结果文件夹", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return core.Result{}, err
	}
	return core.ProcessImages(items, opts, dir,
		func(step string) { runtime.EventsEmit(a.ctx, "pdf-step", step) },
		func() bool { return a.cancel.Load() })
}
func (a *App) CancelProcess()            { a.cancel.Store(true) }
func (a *App) OcrStatus() core.OcrStatus { return core.CheckOcr() }
func (a *App) RunOcr(id int, opts core.OcrOptions) (core.Result, error) {
	if !a.busy.CompareAndSwap(false, true) {
		return core.Result{}, errors.New("已有处理任务运行中")
	}
	defer a.busy.Store(false)
	a.cancel.Store(false)
	items, err := a.queue.Inputs(id)
	if err != nil {
		return core.Result{}, err
	}
	engine, err := core.StartOcrEngine()
	if err != nil {
		return core.Result{}, err
	}
	defer engine.Close()
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择保存位置，将自动创建结果文件夹", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return core.Result{}, err
	}
	return core.RunOcr(items, opts, dir, engine,
		func(step string) { runtime.EventsEmit(a.ctx, "pdf-step", step) },
		func() bool { return a.cancel.Load() })
}
func (a *App) OfficeStatus() core.OfficeStatus { return core.CheckOffice() }
func (a *App) RunOfd(id int, opts core.OfdOptions) (core.Result, error) {
	if !a.busy.CompareAndSwap(false, true) {
		return core.Result{}, errors.New("已有处理任务运行中")
	}
	defer a.busy.Store(false)
	a.cancel.Store(false)
	items, err := a.queue.Inputs(id)
	if err != nil {
		return core.Result{}, err
	}
	var engine core.OcrEngine
	if opts.Mode == "double" {
		engine, err = core.StartOcrEngine()
		if err != nil {
			return core.Result{}, err
		}
		defer engine.Close()
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择保存位置，将自动创建结果文件夹", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return core.Result{}, err
	}
	return core.RunOfd(items, opts, dir, engine,
		func(step string) { runtime.EventsEmit(a.ctx, "pdf-step", step) },
		func() bool { return a.cancel.Load() })
}
func (a *App) RunOffice(id int, opts core.OfficeOptions) (core.Result, error) {
	if !a.busy.CompareAndSwap(false, true) {
		return core.Result{}, errors.New("已有处理任务运行中")
	}
	defer a.busy.Store(false)
	a.cancel.Store(false)
	items, err := a.queue.Inputs(id)
	if err != nil {
		return core.Result{}, err
	}
	if st := core.CheckOffice(); !st.Ready {
		return core.Result{}, errors.New(st.Message)
	}
	var engine core.OcrEngine
	if opts.Output == "ofd-double" {
		engine, err = core.StartOcrEngine()
		if err != nil {
			return core.Result{}, err
		}
		defer engine.Close()
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择保存位置，将自动创建结果文件夹", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return core.Result{}, err
	}
	return core.RunOffice(items, opts, dir, engine,
		func(step string) { runtime.EventsEmit(a.ctx, "pdf-step", step) },
		func() bool { return a.cancel.Load() })
}

// ---- stage 8: archive business ----

func (a *App) RunQc(id int, opts core.QcOptions) (core.QcReport, error) {
	if !a.busy.CompareAndSwap(false, true) {
		return core.QcReport{}, errors.New("已有处理任务运行中")
	}
	defer a.busy.Store(false)
	a.cancel.Store(false)
	items, err := a.queue.Inputs(id)
	if err != nil {
		return core.QcReport{}, err
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择质检报告保存位置，将自动创建结果文件夹", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return core.QcReport{}, err
	}
	return core.RunQc(items, opts, dir,
		func(step string) { runtime.EventsEmit(a.ctx, "pdf-step", step) },
		func() bool { return a.cancel.Load() })
}
func (a *App) ArchiveTemplates() ([]core.MetaTemplate, error) {
	return core.ArchiveTemplates(a.dir)
}
func (a *App) SaveArchiveTemplate(t core.MetaTemplate) (core.MetaTemplate, error) {
	return core.SaveArchiveTemplate(a.dir, t)
}
func (a *App) DeleteArchiveTemplate(id string) error {
	return core.DeleteArchiveTemplate(a.dir, id)
}
func (a *App) ArchiveRecords(templateID string) ([]core.MetaRecord, error) {
	return core.ArchiveRecords(a.dir, templateID)
}
func (a *App) SaveArchiveRecord(docID, fileName, templateID string, values map[string]string) (core.MetaRecord, error) {
	rec, _, err := core.SaveArchiveRecord(a.dir, docID, fileName, templateID, values)
	return rec, err
}
func (a *App) DeleteArchiveRecord(docID string) error {
	return core.DeleteArchiveRecord(a.dir, docID)
}
func (a *App) ValidateArchive(templateID string) ([]core.MetaIssue, error) {
	return core.ValidateArchive(a.dir, templateID)
}
func (a *App) ApplyMetadata(id int, templateID string, common map[string]string, pattern string, overwrite bool) (core.ApplyResult, error) {
	items, err := a.queue.Inputs(id)
	if err != nil {
		return core.ApplyResult{}, err
	}
	return core.ApplyMetadata(a.dir, templateID, items, common, pattern, overwrite)
}
func (a *App) ExportCatalog(templateID, format string) (core.Result, error) {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择目录导出位置，将自动创建结果文件夹", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return core.Result{}, err
	}
	return core.ExportCatalog(a.dir, templateID, format, dir)
}
func (a *App) ImportCatalog(id int, templateID string) (core.ImportResult, error) {
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择要导入的档案目录（CSV 或 Excel）",
		Filters: []runtime.FileFilter{
			{DisplayName: "档案目录 (*.csv;*.xlsx)", Pattern: "*.csv;*.xlsx"},
		},
	})
	if err != nil || path == "" {
		return core.ImportResult{}, err
	}
	var items []core.File
	if id > 0 {
		items, _ = a.queue.Inputs(id) // batch matching is best-effort
	}
	return core.ImportCatalog(a.dir, templateID, path, items)
}
func (a *App) DefaultArchiveRule() core.ArchiveRule { return core.DefaultArchiveRule() }
func (a *App) PreviewArchiveNumbers(rule core.ArchiveRule, count int) (core.ArchivePreview, error) {
	return core.PreviewArchiveNumbers(rule, count)
}
func (a *App) CreateArchiveFolders(rule core.ArchiveRule, count int) (core.Result, error) {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择档号文件夹创建位置", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return core.Result{}, err
	}
	return core.CreateArchiveFolders(rule, count, dir)
}
func (a *App) RunTable(id int, opts core.TableOptions) (core.TableResult, error) {
	if !a.busy.CompareAndSwap(false, true) {
		return core.TableResult{}, errors.New("已有处理任务运行中")
	}
	defer a.busy.Store(false)
	a.cancel.Store(false)
	items, err := a.queue.Inputs(id)
	if err != nil {
		return core.TableResult{}, err
	}
	engine, err := core.StartOcrEngine()
	if err != nil {
		return core.TableResult{}, err
	}
	defer engine.Close()
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择保存位置，将自动创建结果文件夹", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return core.TableResult{}, err
	}
	return core.RunTable(items, opts, dir, engine,
		func(step string) { runtime.EventsEmit(a.ctx, "pdf-step", step) },
		func() bool { return a.cancel.Load() })
}
func (a *App) ExportPages(id int, version string, edits []core.Edit) (core.Result, error) {
	if !a.busy.CompareAndSwap(false, true) {
		return core.Result{}, errors.New("请等待当前操作完成")
	}
	defer a.busy.Store(false)
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择保存位置，将新建文件夹保存 pages.pdf", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return core.Result{}, err
	}
	return a.queue.Export(id, version, edits, dir)
}
func (a *App) BeginImages(id int, version, format string, dpi, count int) (bool, error) {
	if !a.busy.CompareAndSwap(false, true) {
		return false, errors.New("请等待当前操作完成")
	}
	dir, e := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择图片保存位置，将自动创建新文件夹", CanCreateDirectories: true})
	if dir == "" || e != nil {
		a.busy.Store(false)
		return false, e
	}
	batch, e := a.queue.StartImages(id, version, format, dpi, count, dir)
	if e != nil {
		a.busy.Store(false)
		return false, e
	}
	a.images.Store(batch)
	return true, nil
}
func (a *App) SaveImage(seq int, encoded string) error {
	b := a.images.Load()
	if b == nil {
		return errors.New("未开始导出")
	}
	data, e := base64.StdEncoding.DecodeString(encoded)
	if e != nil {
		return e
	}
	return b.Write(seq, data)
}
func (a *App) EndImages(commit bool) (string, error) {
	b := a.images.Swap(nil)
	if b == nil {
		return "", errors.New("未开始导出")
	}
	defer a.busy.Store(false)
	return b.Finish(commit)
}
func main() {
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(exe), "DocTrans-Go-Data")
	if err = os.MkdirAll(dir, 0700); err != nil {
		log.Fatal(err)
	}
	assets, err := fs.Sub(bundle, "dist")
	if err != nil {
		log.Fatal(err)
	}
	a := &App{dir: dir, queue: core.NewQueue(), scan: &core.Scanner{DataDir: dir}}
	err = wails.Run(&options.App{
		Title: "档通 DocTrans · PDF 工具", Width: 1160, Height: 800, MinWidth: 780, MinHeight: 560,
		AssetServer:        &assetserver.Options{Assets: assets, Handler: http.HandlerFunc(a.queue.Preview)},
		Windows:            &windows.Options{WebviewUserDataPath: filepath.Join(dir, "webview")},
		SingleInstanceLock: &options.SingleInstanceLock{UniqueId: "9a6689ca-82a7-4b36-ba4f-9f859c0a56c0"},
		DragAndDrop:        &options.DragAndDrop{EnableFileDrop: true, DisableWebViewDrop: true},
		OnStartup: func(ctx context.Context) {
			a.ctx = ctx
			runtime.OnFileDrop(ctx, func(_, _ int, paths []string) {
				id, err := a.start(paths)
				if err != nil {
					runtime.EventsEmit(ctx, "scan-error", err.Error())
					return
				}
				runtime.EventsEmit(ctx, "scan-added", id)
			})
		},
		OnBeforeClose: func(ctx context.Context) bool {
			if a.busy.Load() {
				runtime.EventsEmit(ctx, "pdf-step", "处理完成后即可关闭窗口")
				return true
			}
			return false
		},
		Bind: []interface{}{a},
	})
	a.queue.Close()
	if err != nil {
		log.Fatal(err)
	}
}
