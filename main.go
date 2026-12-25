package main

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/outofstack/rilo/internal/app"
	"github.com/outofstack/rilo/internal/profiles"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// A desktop profile is self-contained. Do not inherit libpq defaults or service files.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(strings.ToUpper(key), "PG") {
			os.Unsetenv(key)
		}
	}
	dir, err := os.UserConfigDir()
	if runtime.GOOS == "windows" && os.Getenv("LOCALAPPDATA") != "" {
		dir, err = os.Getenv("LOCALAPPDATA"), nil
	}
	if err != nil {
		panic(err)
	}
	desktop := app.New(profiles.Store{Dir: filepath.Join(dir, "Rilo", "profiles")})
	err = wails.Run(&options.App{
		Title: "Rilo", Width: 1280, Height: 840, MinWidth: 820, MinHeight: 620,
		AssetServer:   &assetserver.Options{Assets: assets},
		OnStartup:     desktop.Startup,
		OnBeforeClose: desktop.BeforeClose,
		OnShutdown:    desktop.Shutdown,
		Bind:          []any{desktop},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
