package app

import (
	"context"
	"time"

	wr "github.com/wailsapp/wails/v2/pkg/runtime"
)

type fileDialogs struct {
	folder  func() (string, error)
	save    func(name string) (string, error)
	openCSV func() (string, error)
	confirm func(title, message string) (bool, error)
}

// testDialogs replaces the native dialogs in UI test builds.
var testDialogs fileDialogs

// Startup binds the native dialogs to the Wails window.
func (a *App) Startup(ctx context.Context) {
	idleCtx, stop := context.WithCancel(ctx)
	a.stopIdle = stop
	go func() {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case now := <-tick.C:
				for _, token := range a.expireIdle(idleCtx, now) {
					wr.EventsEmit(ctx, "idle-disconnect", token)
				}
			case <-idleCtx.Done():
				return
			}
		}
	}()
	if a.dialogs.folder == nil {
		a.dialogs = nativeDialogs(ctx)
	}
}

func nativeDialogs(ctx context.Context) fileDialogs {
	return fileDialogs{
		folder: func() (string, error) {
			return wr.OpenDirectoryDialog(ctx, wr.OpenDialogOptions{Title: "Choose SQL autosave folder", CanCreateDirectories: true})
		},
		save: func(name string) (string, error) {
			return wr.SaveFileDialog(ctx, wr.SaveDialogOptions{Title: "Save " + name, DefaultFilename: name})
		},
		openCSV: func() (string, error) {
			return wr.OpenFileDialog(ctx, wr.OpenDialogOptions{
				Title:   "Append CSV rows",
				Filters: []wr.FileFilter{{DisplayName: "CSV files", Pattern: "*.csv"}},
			})
		},
		confirm: func(title, message string) (bool, error) {
			answer, err := wr.MessageDialog(ctx, wr.MessageDialogOptions{Type: wr.QuestionDialog, Title: title, Message: message, Buttons: []string{"Yes", "No"}, DefaultButton: "No", CancelButton: "No"})
			return err == nil && answer == "Yes", err
		},
	}
}

func (a *App) expireIdle(ctx context.Context, now time.Time) []string {
	a.mu.Lock()
	expired := make(map[string]*workspace)
	for token, w := range a.workspaces {
		timeout := time.Duration(w.target.IdleMinutes) * time.Minute
		if timeout > 0 && now.Sub(w.lastUsed) >= timeout && w.busy() == nil {
			expired[token] = w
			delete(a.workspaces, token)
		}
	}
	a.mu.Unlock()
	tokens := make([]string, 0, len(expired))
	for token, w := range expired {
		w.close(ctx)
		tokens = append(tokens, token)
	}
	return tokens
}

// DraftsDirty requests a final editor flush before closing the native window.
// Wails runs calls in parallel, so the editor numbers them and late ones are ignored.
func (a *App) DraftsDirty(dirty bool, call int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if call > a.draftsCall {
		a.draftsDirty, a.draftsCall = dirty, call
	}
}

// BeforeClose asks for confirmation before interrupting work or abandoning transactions.
func (a *App) BeforeClose(ctx context.Context) bool {
	a.mu.Lock()
	if a.draftsDirty {
		a.mu.Unlock()
		wr.EventsEmit(ctx, "flush-drafts")
		return true
	}
	warn := false
	for _, w := range a.workspaces {
		if w.busy() != nil {
			warn = true
			break
		}
	}
	a.mu.Unlock()
	if !warn {
		return false
	}
	ok, _ := a.dialogs.confirm("Close Rilo?", "A request or transaction is open. Closing can interrupt queries and roll back uncommitted changes.")
	return !ok
}

// Shutdown cancels outstanding requests and closes idle connections.
func (a *App) Shutdown(ctx context.Context) {
	if a.stopIdle != nil {
		a.stopIdle()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for token, w := range a.workspaces {
		delete(a.workspaces, token)
		w.close(ctx)
	}
}
