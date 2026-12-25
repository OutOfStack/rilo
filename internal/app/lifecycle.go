package app

import (
	"context"

	"github.com/outofstack/rilo/internal/engine/postgres"
	"github.com/outofstack/rilo/internal/profiles"
	wr "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
}

func (a *App) BeforeClose(ctx context.Context) bool {
	a.mu.Lock()
	warn := false
	for _, s := range a.sessions {
		if s.cancel != nil || inTransaction(s) {
			warn = true
			break
		}
	}
	a.mu.Unlock()
	if !warn {
		return false
	}
	ok, _ := confirm(ctx, "Close Rilo?", "A request or transaction is open. Closing can interrupt queries and roll back uncommitted changes.")
	return !ok
}

func confirm(ctx context.Context, title, message string) (bool, error) {
	answer, err := wr.MessageDialog(ctx, wr.MessageDialogOptions{Type: wr.QuestionDialog, Title: title, Message: message, Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No"})
	return err == nil && answer == "Yes", err
}

func (a *App) Shutdown(context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.sessions {
		if s.cancel != nil {
			s.cancel()
		} else {
			postgres.Close(s.conn)
		}
	}
	a.sessions = nil
	a.token = ""
	a.target = profiles.Target{}
}
