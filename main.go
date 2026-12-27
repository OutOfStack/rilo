// Command rilo starts the desktop database client.
package main

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/outofstack/rilo/internal/app"
	"github.com/outofstack/rilo/internal/profiles"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

// testOptions lets UI test builds open the webview to Playwright.
var testOptions = func(*application.Options, *application.WebviewWindowOptions) {}

// windowProc sees window messages before Wails. It is set only on Windows.
var windowProc func(hwnd uintptr, msg uint32, wParam, lParam uintptr) (uintptr, bool)

// systemDark reports the system theme before the app runs, when Wails cannot tell yet.
// ponytail: only Windows sets it. On a dark Mac the window is white until the page loads.
var systemDark = func() bool { return false }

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
	var window *application.WebviewWindow
	options := application.Options{
		Name:       "Rilo",
		Services:   []application.Service{application.NewService(desktop)},
		Assets:     application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		ShouldQuit: desktop.ShouldQuit,
		Mac:        application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		Windows:    application.WindowsOptions{WndProcInterceptor: windowProc},
		// Two windows on the same data would overwrite each other's autosaved SQL.
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: instanceID(dir),
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if window != nil {
					window.UnMinimise()
					window.Focus()
				}
			},
		},
	}
	windowOptions := application.WebviewWindowOptions{
		Name: app.WindowName, Title: "Rilo", Width: 1280, Height: 840, MinWidth: 820, MinHeight: 620,
		// On Windows the header replaces the title bar. See windowButtons in ui.ts.
		Frameless: runtime.GOOS == "windows",
		Windows:   application.WindowsWindow{NonClientRegionSupport: true},
	}
	// The window itself reports settings that cannot be read.
	if settings, e := desktop.Settings(); e == nil {
		applyTheme(&windowOptions, settings.Theme)
	}
	testOptions(&options, &windowOptions)
	wails := application.New(options)
	window = wails.Window.NewWithOptions(windowOptions)
	// Closing the window quits, so ShouldQuit is the only place that can refuse.
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		event.Cancel()
		wails.Quit()
	})
	err = wails.Run()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// applyTheme sets the theme of the parts that the page does not draw, and tells the page which one to use.
func applyTheme(o *application.WebviewWindowOptions, theme string) {
	o.URL = "/?theme=" + url.QueryEscape(theme)
	dark := systemDark()
	switch theme {
	case "light":
		dark = false
		o.Windows.Theme = application.Light
		o.Mac.Appearance = application.NSAppearanceNameAqua
	case "dark":
		dark = true
		o.Windows.Theme = application.Dark
		o.Mac.Appearance = application.NSAppearanceNameDarkAqua
	}
	// Equal to --bg in workspace.css.
	o.BackgroundColour = application.NewRGB(0xff, 0xff, 0xff)
	if dark {
		o.BackgroundColour = application.NewRGB(0x1b, 0x1f, 0x2a)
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
