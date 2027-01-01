package app

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/outofstack/rilo/internal/profiles"
)

// Settings holds application preferences, separate from database credentials.
type Settings struct {
	DraftFolder        string
	DisconnectPrevious bool
	// Theme is light, dark or empty to follow the system.
	Theme string
}

var errDraftFolder = errors.New("choose a SQL folder with the folder picker")

// Settings returns the saved preferences or the first-run defaults.
func (a *App) Settings() (Settings, error) {
	s := Settings{DraftFolder: filepath.Join(a.store.Dir, "drafts")}
	data, err := os.ReadFile(filepath.Join(a.store.Dir, "settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal(data, &s); err != nil {
		return s, err
	}
	if !filepath.IsAbs(s.DraftFolder) {
		return s, errDraftFolder
	}
	return s, nil
}

// ChooseDraftFolder authorizes the directory selected in the native dialog.
func (a *App) ChooseDraftFolder() (string, error) {
	dir, err := a.dialogs.folder()
	if err == nil && dir != "" {
		a.mu.Lock()
		a.chosenFolder = dir
		a.mu.Unlock()
	}
	return dir, err
}

// SaveSettings accepts only the current or explicitly chosen autosave location.
func (a *App) SaveSettings(s Settings) error {
	current, err := a.Settings()
	if err != nil {
		return err
	}
	a.mu.Lock()
	chosen := a.chosenFolder
	a.mu.Unlock()
	if s.DraftFolder != current.DraftFolder {
		if !filepath.IsAbs(s.DraftFolder) || s.DraftFolder != chosen {
			return errDraftFolder
		}
		probe, e := os.CreateTemp(chosen, ".rilo-*")
		if e != nil {
			return e
		}
		if e = probe.Close(); e != nil {
			return e
		}
		if e = os.Remove(probe.Name()); e != nil {
			return e
		}
		if e = copyClosed(current.DraftFolder, chosen); e != nil {
			return e
		}
	}
	if err = os.MkdirAll(a.store.Dir, 0700); err != nil {
		return err
	}
	return profiles.WriteFile(context.Background(), filepath.Join(a.store.Dir, "settings.json"), func(w io.Writer) error { return json.MarshalWrite(w, s) })
}
