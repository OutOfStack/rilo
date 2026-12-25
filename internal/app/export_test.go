package app

import (
	"io"

	"github.com/outofstack/rilo/internal/engine/postgres"
)

// Exercise transfers without opening native file dialogs.
var ExportRows = exportRows

func ImportCSVForTest(a *App, token string, file io.Reader, obj postgres.Relation) (string, error) {
	return a.importCSV(token, file, obj, func(string) bool { return true })
}
