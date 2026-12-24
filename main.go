package main

import (
	"embed"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"gitdock/internal/env"
	"gitdock/internal/ipc"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

func buildDarwinMenu(app *App) *menu.Menu {
	appMenu := menu.NewMenu()

	// Custom application menu omitting Cmd+H ("Hide") so Cmd+H triggers Project Search.
	gitDockMenu := appMenu.AddSubmenu("GitDock")
	gitDockMenu.AddText("退出 GitDock", keys.CmdOrCtrl("q"), func(_ *menu.CallbackData) {
		if ctx := app.getCtx(); ctx != nil {
			wailsruntime.Quit(ctx)
		}
	})

	appMenu.Append(menu.EditMenu())

	navMenu := appMenu.AddSubmenu("查找")
	navMenu.AddText("全项目搜索", keys.CmdOrCtrl("h"), func(_ *menu.CallbackData) {
		app.emitEvent("shortcut:project-search")
	})
	navMenu.AddText("全项目搜索 (Ctrl+H)", keys.Control("h"), func(_ *menu.CallbackData) {
		app.emitEvent("shortcut:project-search")
	})
	navMenu.AddText("复制相对路径", keys.Combo("c", keys.ControlKey, keys.OptionOrAltKey, keys.CmdOrCtrlKey), func(_ *menu.CallbackData) {
		app.emitEvent("shortcut:copy-rel-path")
	})

	appMenu.Append(menu.WindowMenu())
	return appMenu
}

func main() {
	var initialOpen *ipc.OpenFileRequest
	if req, ok := ipc.ParseOpenFileArgs(os.Args[1:]); ok {
		if err := ipc.SendOpenFile(req); err == nil {
			return
		}
		initialOpen = &req
	}

	env.HydrateLoginShellEnv()

	app := NewApp()
	if initialOpen != nil {
		app.SetInitialOpenFile(*initialOpen)
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		<-sigCh
		if app.proxyMgr != nil {
			app.proxyMgr.Shutdown()
		}
		if ctx := app.getCtx(); ctx != nil {
			wailsruntime.Quit(ctx)
			select {
			case <-sigCh:
			case <-time.After(1500 * time.Millisecond):
			}
		}
		os.Exit(0)
	}()

	opts := &options.App{
		Title:     "GitDock",
		Width:     1380,
		Height:    860,
		MinWidth:  1024,
		MinHeight: 640,
		Frameless: false,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 24, G: 26, B: 32, A: 1},
		DragAndDrop: &options.DragAndDrop{
			EnableFileDrop:     true,
			DisableWebViewDrop: false,
		},
		OnStartup:  app.startup,
		OnShutdown: app.shutdown,
		Bind: []interface{}{
			app,
		},
	}

	if runtime.GOOS == "darwin" {
		opts.Menu = buildDarwinMenu(app)
		opts.Mac = &mac.Options{
			TitleBar: mac.TitleBarHiddenInset(),
			About: &mac.AboutInfo{
				Title:   "GitDock",
				Message: "多工程轻量可视化 Git 工作台",
			},
			OnFileOpen: func(filePath string) {
				cleaned := strings.TrimSpace(filePath)
				if cleaned == "" {
					return
				}
				app.handleExternalOpenFile(ipc.OpenFileRequest{
					FilePath: cleaned,
					Line:     1,
					Col:      1,
				})
			},
		}
	}

	if err := wails.Run(opts); err != nil {
		println("Error:", err.Error())
	}
}
