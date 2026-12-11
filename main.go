package main

import (
	"embed"
	"runtime"

	"gitdock/internal/env"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	env.HydrateLoginShellEnv()

	app := NewApp()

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
		opts.Mac = &mac.Options{
			TitleBar: mac.TitleBarHiddenInset(),
			About: &mac.AboutInfo{
				Title:   "GitDock",
				Message: "多工程轻量可视化 Git 工作台",
			},
		}
	}

	if err := wails.Run(opts); err != nil {
		println("Error:", err.Error())
	}
}
