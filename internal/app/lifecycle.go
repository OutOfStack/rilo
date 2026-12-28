package app

import (
	"context"
	"runtime"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// WindowName identifies the main window.
const WindowName = "main"

type fileDialogs struct {
	folder       func() (string, error)
	save         func(name string) (string, error)
	openCSV      func() (string, error)
	openDatabase func() (string, error)
	confirm      func(title, message string) (bool, error)
	copy         func(text string) bool
	openURL      func(url string) error
}

// testDialogs replaces the native dialogs in UI test builds.
var testDialogs fileDialogs

// ServiceStartup starts the idle timer and binds the native dialogs.
func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	idleCtx, stop := context.WithCancel(ctx)
	a.stopIdle = stop
	go func() {
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case now := <-tick.C:
				for _, token := range a.expireIdle(idleCtx, now) {
					application.Get().Event.Emit("idle-disconnect", token)
				}
			case <-idleCtx.Done():
				return
			}
		}
	}()
	if a.dialogs.folder == nil {
		a.dialogs = nativeDialogs()
	}
	return nil
}

func nativeDialogs() fileDialogs {
	dialogs := application.Get().Dialog
	window, _ := application.Get().Window.GetByName(WindowName)
	return fileDialogs{
		folder: func() (string, error) {
			return picked(dialogs.OpenFileWithOptions(&application.OpenFileDialogOptions{
				Title: "Choose SQL autosave folder", CanChooseDirectories: true, CanCreateDirectories: true, Window: window,
			}).PromptForSingleSelection())
		},
		save: func(name string) (string, error) {
			return picked(dialogs.SaveFileWithOptions(&application.SaveFileDialogOptions{
				Title: "Save " + name, Filename: name, CanCreateDirectories: true, Window: window,
			}).PromptForSingleSelection())
		},
		openCSV: func() (string, error) {
			return picked(dialogs.OpenFileWithOptions(&application.OpenFileDialogOptions{
				Title: "Append CSV rows", CanChooseFiles: true, Window: window,
				Filters: []application.FileFilter{{DisplayName: "CSV files", Pattern: "*.csv"}},
			}).PromptForSingleSelection())
		},
		openDatabase: func() (string, error) {
			return picked(dialogs.OpenFileWithOptions(&application.OpenFileDialogOptions{
				Title: "Choose a SQLite database", CanChooseFiles: true, Window: window,
				Filters: []application.FileFilter{
					{DisplayName: "SQLite databases", Pattern: "*.db;*.sqlite;*.sqlite3;*.db3"},
					{DisplayName: "All files", Pattern: "*.*"},
				},
			}).PromptForSingleSelection())
		},
		confirm: func(title, message string) (bool, error) {
			answer := make(chan bool, 1)
			question := dialogs.Question().SetTitle(title).SetMessage(message)
			question.AddButton("Yes").OnClick(func() { answer <- true })
			no := question.AddButton("No").OnClick(func() { answer <- false })
			question.SetDefaultButton(no).SetCancelButton(no)
			// A macOS sheet cannot answer while ShouldQuit blocks the main thread.
			if runtime.GOOS == "windows" {
				question.AttachToWindow(window)
			}
			question.Show()
			return <-answer, nil
		},
		copy:    application.Get().Clipboard.SetText,
		openURL: application.Get().Browser.OpenURL,
	}
}

// picked treats a cancelled dialog as an empty choice. Wails keeps this Windows error internal.
func picked(path string, err error) (string, error) {
	if err != nil && err.Error() == "cancelled by user" {
		return "", nil
	}
	return path, err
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

// ShouldQuit asks for confirmation before interrupting work or abandoning transactions.
//
//wails:ignore
func (a *App) ShouldQuit() bool {
	a.mu.Lock()
	if a.draftsDirty {
		a.mu.Unlock()
		application.Get().Event.Emit("flush-drafts")
		return false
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
		return true
	}
	ok, _ := a.dialogs.confirm("Close Rilo?", "A request or transaction is open. Closing can interrupt queries and roll back uncommitted changes.")
	return ok
}

// ServiceShutdown cancels outstanding requests and closes idle connections.
func (a *App) ServiceShutdown() error {
	if a.stopIdle != nil {
		a.stopIdle()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for token, w := range a.workspaces {
		delete(a.workspaces, token)
		w.close(context.Background())
	}
	return nil
}
