package app

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/profiles"
)

// BeforeResolveForTest simulates a vault prompt during target resolution.
func BeforeResolveForTest(a *App, wait func()) {
	a.resolve = func(p profiles.Profile, password string) (profiles.Target, error) {
		wait()
		return a.store.Resolve(p, password)
	}
}

// ExpireIdleForTest runs an idle sweep without sleeping.
func ExpireIdleForTest(a *App, now time.Time) []string {
	return a.expireIdle(context.Background(), now)
}

// ChooseFolderForTest provides a native folder picker result.
func ChooseFolderForTest(a *App, dir string) {
	a.dialogs.folder = func() (string, error) { return dir, nil }
}

// DraftsPendingForTest reports whether closing would first ask the editor to save.
func DraftsPendingForTest(a *App) bool {
	return a.draftsDirty
}

// SetReleaseForTest pretends to be a released version and changes where updates are looked up.
func SetReleaseForTest(t *testing.T, current, url string) {
	t.Helper()
	oldVersion, oldURL := version, latestReleaseURL
	version, latestReleaseURL = current, url
	t.Cleanup(func() { version, latestReleaseURL = oldVersion, oldURL })
}

// ExportRows writes a result without opening a native save dialog.
var ExportRows = exportRows

// ImportCSVForTest runs a preapproved import without opening native dialogs.
func ImportCSVForTest(a *App, token string, file io.Reader, obj engine.Relation) (string, error) {
	return a.importCSV(token, file, obj, func(string) bool { return true })
}

// SaveToForTest answers the save dialog with path. An empty path cancels it.
func SaveToForTest(a *App, path string) {
	a.dialogs.save = func(string) (string, error) { return path, nil }
}
