//go:build desktop || server

// Command desktop is the Heimwright desktop app. Build it with -tags desktop,
// which keeps the GUI libraries out of the server's build.
package main

import (
	"embed"
	"log"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/Echnachton/heimwright/internal/desktop"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	config, err := os.UserConfigDir()
	if err != nil {
		log.Fatal(err)
	}
	var app *application.App
	core, err := desktop.New(filepath.Join(config, "heimwright"),
		func(url string) error { return app.Browser.OpenURL(url) },
		func(name string, data any) { app.Event.Emit(name, data) })
	if err != nil {
		log.Fatal(err)
	}
	app = application.New(application.Options{
		Name:        "Heimwright",
		Description: "Preview and run your Ansible playbooks",
		Services:    []application.Service{application.NewService(core)},
		Assets:      application.AssetOptions{Handler: application.BundledAssetFileServer(assets)},
		Mac:         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		OnShutdown:  core.Stop,
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{Title: "Heimwright", Width: 1100, Height: 800, MinWidth: 480, MinHeight: 480, URL: "/"})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
