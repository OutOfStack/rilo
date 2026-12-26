// Command rilo starts the desktop database client.
package main

import (
	"context"
	"crypto/sha256"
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
	wr "github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	// A desktop profile is self-contained. Do not inherit libpq defaults or service files.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(strings.ToUpper(key), "PG") {
			if err := os.Unsetenv(key); err != nil {
				fmt.Fprintln(os.Stderr, "Could not clear PostgreSQL environment settings:", err)
				os.Exit(1)
			}
		}
	}
	dir, err := dataDir()
	if err == nil {
		err = os.MkdirAll(dir, 0700)
	}
	if err == nil {
		// Two paths to one folder must share an instance lock.
		// ponytail: Go does not resolve Windows junctions. Use a lock file in the folder if that matters.
		dir, err = filepath.EvalSymlinks(dir)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Could not open the Rilo data folder:", err)
		os.Exit(1)
	}
	desktop := app.New(profiles.Store{Dir: filepath.Join(dir, "profiles")})
	started := make(chan context.Context, 1)
	err = wails.Run(&options.App{
		Title: "Rilo", Width: 1280, Height: 840, MinWidth: 820, MinHeight: 620,
		AssetServer: &assetserver.Options{Assets: assets},
		OnStartup: func(ctx context.Context) {
			desktop.Startup(ctx)
			started <- ctx
		},
		OnBeforeClose: desktop.BeforeClose,
		OnShutdown:    desktop.Shutdown,
		Bind:          []any{desktop},
		// Two windows on the same data would overwrite each other's autosaved SQL.
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId: instanceID(dir),
			OnSecondInstanceLaunch: func(options.SecondInstanceData) {
				ctx := <-started
				started <- ctx
				wr.WindowUnminimise(ctx)
				wr.WindowShow(ctx)
			},
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// dataDir returns the folder for profiles, settings and drafts.
// RILO_DATA_DIR starts a session that is separate from the user's own data.
func dataDir() (string, error) {
	if dir := os.Getenv("RILO_DATA_DIR"); dir != "" {
		return filepath.Abs(dir)
	}
	if dir := os.Getenv("LOCALAPPDATA"); runtime.GOOS == "windows" && dir != "" {
		return filepath.Join(dir, "Rilo"), nil
	}
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "Rilo"), err
}

// instanceID allows one window per data folder. Windows and macOS paths ignore case.
func instanceID(dir string) string {
	return fmt.Sprintf("com.github.outofstack.rilo.%x", sha256.Sum256([]byte(strings.ToLower(dir))))
}
