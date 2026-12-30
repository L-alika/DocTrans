package main

import (
	"context"
	"doctrans/desktop/internal/core"
	"embed"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"io/fs"
	"log"
	"os"
	"path/filepath"
)

//go:embed all:dist
var bundle embed.FS

type App struct {
	ctx   context.Context
	queue *core.Queue
	scan  *core.Scanner
	dir   string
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
		Title: "档通 DocTrans · 文件预检", Width: 1160, Height: 800, MinWidth: 780, MinHeight: 560,
		AssetServer:        &assetserver.Options{Assets: assets},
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
		Bind: []interface{}{a},
	})
	a.queue.Close()
	if err != nil {
		log.Fatal(err)
	}
}
