package main

import (
	"context"
	"doctrans/desktop/internal/core"
	"doctrans/desktop/internal/datadir"
	"doctrans/desktop/internal/fixedwebview"
	"embed"
	"encoding/base64"
	"errors"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	syswindows "golang.org/x/sys/windows"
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
	duplex core.DuplexSessions
	scan   *core.Scanner
	dir    string
	// Stage 9: persistent task center, folder watching, full-text index.
	center    *core.TaskCenter
	centerErr error
	watch     *core.WatchService
	watchErr  error
	index     *core.FulltextIndex
	indexErr  error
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

// ---- stage 9: task center, folder watching, full-text search ----
//
// The main batch conversions (image processing, OCR, OFD, Office,
// table recognition and the whole-batch PDF operations) run as
// persistent tasks: CreateBatchTask records the task in the data
// directory and starts it; progress, pause/cancel/resume/retry live
// in the task center panel and survive restarts.

func (a *App) CreateBatchTask(id int, spec core.BatchSpec) (core.BatchTask, error) {
	if a.center == nil {
		return core.BatchTask{}, a.centerErr
	}
	// Stage 10 licensing: after the trial, new conversions need a
	// license covering the feature. Existing data is never gated.
	feature := map[string]string{
		"convert": "convert", "process": "convert", "ocr": "ocr",
		"table": "ocr", "ofd": "ofd", "office": "office",
	}[spec.Op]
	if feature == "" {
		feature = "convert"
	}
	if err := core.RequireFeature(a.dir, feature); err != nil {
		return core.BatchTask{}, err
	}
	items, err := a.queue.Inputs(id)
	if err != nil {
		return core.BatchTask{}, err
	}
	// Fail fast on missing components instead of creating a task
	// that can only pause; a task created earlier still pauses and
	// can continue once the component is installed.
	switch spec.Op {
	case "ocr", "table":
		if st := core.CheckOcr(); !st.Ready {
			return core.BatchTask{}, errors.New(st.Message)
		}
	case "ofd":
		if spec.Ofd.Mode == "double" {
			if st := core.CheckOcr(); !st.Ready {
				return core.BatchTask{}, errors.New(st.Message)
			}
		}
	case "office":
		if st := core.CheckOffice(); !st.Ready {
			return core.BatchTask{}, errors.New(st.Message)
		}
		if spec.Office.Output == "ofd-double" {
			if st := core.CheckOcr(); !st.Ready {
				return core.BatchTask{}, errors.New(st.Message)
			}
		}
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{Title: "选择保存位置，将自动创建结果文件夹", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return core.BatchTask{}, err
	}
	task, err := a.center.Create("", spec, items, dir, false, "manual")
	if err != nil {
		return core.BatchTask{}, err
	}
	if err := a.center.Start(task.ID); err != nil {
		return core.BatchTask{}, err
	}
	return task, nil
}
func (a *App) BatchTasks() ([]core.BatchTask, error) {
	if a.center == nil {
		return nil, a.centerErr
	}
	return a.center.List(), nil
}
func (a *App) ControlBatchTask(id, action string) error {
	if a.center == nil {
		return a.centerErr
	}
	return a.center.Control(id, action)
}
func (a *App) RetryBatchItem(id string, index int) error {
	if a.center == nil {
		return a.centerErr
	}
	return a.center.RetryItem(id, index)
}
func (a *App) CancelProcess()            { a.cancel.Store(true) }
func (a *App) OcrStatus() core.OcrStatus { return core.CheckOcr() }
func (a *App) OfficeStatus() core.OfficeStatus {
	return core.CheckOffice()
}

func (a *App) WatchRules() ([]core.WatchRuleView, error) {
	if a.watch == nil {
		return nil, a.watchErr
	}
	return a.watch.Rules(), nil
}
func (a *App) SaveWatchRule(rule core.WatchRule) (core.WatchRule, error) {
	if a.watch == nil {
		return core.WatchRule{}, a.watchErr
	}
	return a.watch.SaveRule(rule)
}
func (a *App) DeleteWatchRule(id string) error {
	if a.watch == nil {
		return a.watchErr
	}
	return a.watch.DeleteRule(id)
}
func (a *App) SetWatchEnabled(id string, enabled bool) error {
	if a.watch == nil {
		return a.watchErr
	}
	return a.watch.SetEnabled(id, enabled)
}
func (a *App) ScanWatchNow(id string) (int, error) {
	if a.watch == nil {
		return 0, a.watchErr
	}
	return a.watch.ScanNow(id)
}
func (a *App) RetryWatchFailed(id string) (int, error) {
	if a.watch == nil {
		return 0, a.watchErr
	}
	return a.watch.RetryFailed(id)
}
func (a *App) WatchHistory(ruleID string) ([]core.WatchHistory, error) {
	if a.watch == nil {
		return nil, a.watchErr
	}
	return a.watch.History(ruleID, 50), nil
}
func (a *App) PickDirectory(title string) (string, error) {
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: title, CanCreateDirectories: true})
}

func (a *App) FulltextStats() (core.FulltextStats, error) {
	if a.index == nil {
		return core.FulltextStats{}, a.indexErr
	}
	return a.index.Stats(), nil
}
func (a *App) SearchFulltext(query string) (core.SearchResult, error) {
	if a.index == nil {
		return core.SearchResult{}, a.indexErr
	}
	return a.index.Search(query, 100), nil
}
func (a *App) IndexBatch(id int) (core.IndexResult, error) {
	if a.index == nil {
		return core.IndexResult{}, a.indexErr
	}
	if !a.busy.CompareAndSwap(false, true) {
		return core.IndexResult{}, errors.New("已有处理任务运行中")
	}
	defer a.busy.Store(false)
	items, err := a.queue.Inputs(id)
	if err != nil {
		return core.IndexResult{}, err
	}
	paths := make([]string, len(items))
	for i, item := range items {
		paths[i] = item.Path
	}
	return a.index.IndexFiles(paths,
		func(step string) { runtime.EventsEmit(a.ctx, "pdf-step", step) }), nil
}
func (a *App) IndexFolder() (core.IndexResult, error) {
	if a.index == nil {
		return core.IndexResult{}, a.indexErr
	}
	if !a.busy.CompareAndSwap(false, true) {
		return core.IndexResult{}, errors.New("已有处理任务运行中")
	}
	defer a.busy.Store(false)
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择要建全文索引的文件夹（递归索引 PDF/OFD 文字层）"})
	if err != nil || dir == "" {
		return core.IndexResult{}, err
	}
	return a.index.IndexDir(dir,
		func(step string) { runtime.EventsEmit(a.ctx, "pdf-step", step) })
}
func (a *App) PruneFulltext() (int, error) {
	if a.index == nil {
		return 0, a.indexErr
	}
	return a.index.Prune()
}
func (a *App) ClearFulltext() error {
	if a.index == nil {
		return a.indexErr
	}
	return a.index.Clear()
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
func (a *App) ExportPages(id int, version string, edits []core.Edit) (core.Result, error) {
	if err := core.RequireFeature(a.dir, "convert"); err != nil {
		return core.Result{}, err
	}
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
	if err := core.RequireFeature(a.dir, "convert"); err != nil {
		return false, err
	}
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

// ---- stage 10: licensing, update check, legacy migration ----

func (a *App) LicenseStatus() core.LicenseStatus {
	return core.CurrentLicenseStatus(a.dir)
}
func (a *App) ActivateLicense(code string) (core.LicenseStatus, error) {
	return core.ActivateLicense(a.dir, code)
}
func (a *App) ImportLicenseFile() (core.LicenseStatus, error) {
	path, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择授权文件（license.dat 或含授权码的文本文件）",
		Filters: []runtime.FileFilter{
			{DisplayName: "授权文件 (*.dat;*.txt)", Pattern: "*.dat;*.txt"},
		},
	})
	if err != nil || path == "" {
		return core.CurrentLicenseStatus(a.dir), err
	}
	return core.ImportLicenseFile(a.dir, path)
}
func (a *App) DeactivateLicense() (core.LicenseStatus, error) {
	return core.DeactivateLicense(a.dir)
}
func (a *App) AppVersion() string { return core.AppVersion }
func (a *App) UpdateConfig() core.UpdateConfig {
	return core.LoadUpdateConfig(a.dir)
}
func (a *App) SaveUpdateConfig(cfg core.UpdateConfig) error {
	return core.SaveUpdateConfig(a.dir, cfg)
}
func (a *App) CheckUpdate() (core.UpdateInfo, error) {
	cfg := core.LoadUpdateConfig(a.dir)
	return core.CheckUpdate(a.ctx, cfg.ManifestURL, core.AppVersion)
}
func (a *App) DownloadUpdate() (string, error) {
	cfg := core.LoadUpdateConfig(a.dir)
	info, err := core.CheckUpdate(a.ctx, cfg.ManifestURL, core.AppVersion)
	if err != nil {
		return "", err
	}
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "选择更新安装包保存位置（下载后请手动运行安装）", CanCreateDirectories: true})
	if err != nil || dir == "" {
		return "", err
	}
	return core.DownloadUpdate(a.ctx, info, dir)
}
func (a *App) LegacyCandidates() []core.LegacyCandidate {
	return core.LegacyCandidates()
}
func (a *App) MigrateLegacy(sourceRoot string, dryRun bool) (core.MigrationReport, error) {
	if sourceRoot == "" {
		dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
			Title: "选择旧版数据目录（旧安装目录的 data，或用户目录下的 .pdfutil）"})
		if err != nil || dir == "" {
			return core.MigrationReport{}, err
		}
		sourceRoot = dir
	}
	r, err := core.MigrateLegacyData(sourceRoot, a.dir, dryRun)
	if err == nil && !dryRun && r.Errors == 0 && a.center != nil {
		err = a.center.ReloadLegacyHistory()
	}
	return r, err
}

// Set to yes by the offline installer build; developer builds may use a system runtime.
var requireFixedWebView2 = "no"

// Keep the kernel lease rooted until the OS actually terminates this process.
// OnBeforeClose marks tasks paused but background work may still be finishing
// after the Wails event loop returns; do not close this handle early.
var startupDataLease *datadir.Lease

func showStartupError(message string) {
	// There is no visible console in the distributed Windows GUI application.
	text, err := syswindows.UTF16PtrFromString(message)
	if err != nil {
		text, _ = syswindows.UTF16PtrFromString("无法启动桌面界面，请使用完整安装包修复。")
	}
	title, _ := syswindows.UTF16PtrFromString("档通无法启动")
	_, _ = syswindows.MessageBox(0, text, title, syswindows.MB_OK|syswindows.MB_ICONERROR)
}
func main() {
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	webviewDir, err := fixedwebview.Resolve(exe, requireFixedWebView2 == "yes")
	if err != nil {
		showStartupError(err.Error())
		os.Exit(1)
	}
	lease, err := datadir.Open(exe, os.Getenv("DOCTRANS_DATA_DIR"), os.Getenv("DOCTRANS_INSTALL_ID"))
	if err != nil {
		showStartupError("无法打开用户数据目录。\n" + err.Error())
		os.Exit(1)
	}
	startupDataLease = lease
	dir := startupDataLease.Dir()
	assets, err := fs.Sub(bundle, "dist")
	if err != nil {
		log.Fatal(err)
	}
	a := &App{dir: dir, queue: core.NewQueue(), scan: &core.Scanner{DataDir: dir}}
	a.center, a.centerErr = core.NewTaskCenter(dir)
	a.index, a.indexErr = core.NewFulltextIndex(dir)
	if a.center != nil {
		a.watch, a.watchErr = core.NewWatchService(dir, a.center)
		a.center.SetHooks(
			func(task core.BatchTask) {
				if a.ctx != nil {
					runtime.EventsEmit(a.ctx, "batch-task", task.ID)
				}
			},
			func(outputPath string) {
				// Products with a text layer join the full-text
				// index automatically; failures never fail the task.
				if a.index != nil {
					a.index.IndexFilesDeferred([]string{outputPath})
				}
			})
	} else {
		a.watchErr = a.centerErr
	}
	err = wails.Run(&options.App{
		Title: "档通 DocTrans · PDF 工具", Width: 1160, Height: 800, MinWidth: 780, MinHeight: 560,
		AssetServer:        &assetserver.Options{Assets: assets, Handler: a.duplex.AssetHandler(a.queue, http.HandlerFunc(a.queue.Preview))},
		Windows:            &windows.Options{WebviewBrowserPath: webviewDir, WebviewUserDataPath: filepath.Join(dir, "webview")},
		SingleInstanceLock: &options.SingleInstanceLock{UniqueId: "9a6689ca-82a7-4b36-ba4f-9f859c0a56c0"},
		DragAndDrop:        &options.DragAndDrop{EnableFileDrop: true, DisableWebViewDrop: true},
		OnStartup: func(ctx context.Context) {
			a.ctx = ctx
			if a.watch != nil {
				a.watch.Start()
			}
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
			// Batch tasks persist: pause them and let the program
			// close; they can continue on the next start.
			if a.watch != nil {
				a.watch.Stop()
			}
			if a.center != nil {
				a.center.SuspendAll()
			}
			if a.index != nil {
				a.index.Flush()
			}
			return false
		},
		Bind: []interface{}{a},
	})
	a.queue.Close()
	if err != nil {
		if webviewDir != "" {
			// Wails also checks the actual browser version; a partial or stale
			// fixed distribution must not fail only in an invisible console.
			showStartupError("桌面界面启动失败。请检查本地安装是否完整。\n界面组件：" + webviewDir + "\n" + err.Error())
		}
		log.Fatal(err)
	}
}
