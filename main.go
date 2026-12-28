package main

import (
	"embed"
	"log"
	"runtime"

	"github.com/jun3372/docker-downloader/internal/downloader"
	"github.com/jun3372/docker-downloader/internal/services"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend/dist
var assets embed.FS

func init() {
	application.RegisterEvent[downloader.Snapshot]("download:progress")
}

func main() {
	app := application.New(application.Options{
		Name:        "Docker 镜像下载器",
		Description: "基于 Docker Registry HTTP API 的高速镜像 tar 下载器",
		Services: []application.Service{
			application.NewService(services.NewDownloadService()),
			application.NewService(services.NewProjectService()),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	winOpts := application.WebviewWindowOptions{
		Name:             "main",
		Title:            "Docker 镜像下载器",
		Width:            1200,
		Height:           780,
		MinWidth:         960,
		MinHeight:        640,
		BackgroundColour: application.NewRGB(245, 247, 250),
		URL:              "/",
	}
	// macOS 隐藏标题栏但保留原生红绿灯按钮；Windows / Linux 使用无边框窗口 + 前端窗口控制按钮。
	if runtime.GOOS == "windows" || runtime.GOOS == "linux" {
		winOpts.Frameless = true
	} else {
		winOpts.Mac = application.MacWindow{
			TitleBar: application.MacTitleBarHidden,
		}
	}
	app.Window.NewWithOptions(winOpts)

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
