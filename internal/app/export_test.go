package app

import (
	"context"
	"io"
	"time"

	"github.com/outofstack/rilo/internal/engine/postgres"
)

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

// ExportRows writes a result without opening a native save dialog.
var ExportRows = exportRows

// ImportCSVForTest runs a preapproved import without opening native dialogs.
func ImportCSVForTest(a *App, token string, file io.Reader, obj postgres.Relation) (string, error) {
	return a.importCSV(token, file, obj, func(string) bool { return true })
}
