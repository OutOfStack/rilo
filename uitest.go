//go:build uitest

package main

import (
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
)

// The UI tests attach Playwright to the webview. Release builds leave this file out.
func init() {
	testOptions = func(options *application.Options, window *application.WebviewWindowOptions) {
		options.Windows.AdditionalBrowserArgs = []string{
			"--remote-debugging-port=" + os.Getenv("RILO_TEST_CDP_PORT"),
			// Keep drawing while the window is off screen or covered.
			"--disable-backgrounding-occluded-windows",
			"--disable-renderer-backgrounding",
		}
		options.Windows.DisabledFeatures = []string{"CalculateNativeWinOcclusion"}
		if os.Getenv("RILO_SHOW_WINDOW") == "" {
			window.ShowInactive = true
			window.InitialPosition = application.WindowXY
			window.X, window.Y = -20000, -20000
			window.Windows.ExStyle = w32.WS_EX_CONTROLPARENT | w32.WS_EX_TOOLWINDOW | w32.WS_EX_NOACTIVATE
		}
	}
}
