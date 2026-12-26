package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/outofstack/rilo/internal/profiles"
)

// Draft contains only editor text and its stable tab and connection IDs.
type Draft struct {
	ID        string
	ProfileID string
	SQL       string
}

// SavedDrafts lists the restored drafts and the files that could not be read.
type SavedDrafts struct {
	Drafts     []Draft
	Unreadable []string
}

var (
	draftName    = regexp.MustCompile(`^([0-9]{13}-[0-9]{1,10})_([A-Z2-7]{26})\.sql$`)
	errDraftName = errors.New("invalid draft name")
)

// Drafts restores open tabs in creation order without opening database sessions.
func (a *App) Drafts() (SavedDrafts, error) {
	saved := SavedDrafts{Drafts: []Draft{}, Unreadable: []string{}}
	settings, err := a.Settings()
	if err != nil {
		return saved, err
	}
	dir := settings.DraftFolder
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return saved, nil
	}
	if err != nil {
		return saved, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return saved, err
	}
	defer func() { _ = root.Close() }()
	for _, entry := range entries {
		parts := draftName.FindStringSubmatch(entry.Name())
		if parts == nil || !entry.Type().IsRegular() {
			continue
		}
		data, e := root.ReadFile(entry.Name())
		if e != nil {
			// One locked file must not hide the other tabs.
			saved.Unreadable = append(saved.Unreadable, entry.Name())
			continue
		}
		saved.Drafts = append(saved.Drafts, Draft{ID: parts[1], ProfileID: parts[2], SQL: string(data)})
	}
	return saved, nil
}

func (a *App) draftPath(id, profileID string) (string, error) {
	name := id + "_" + profileID + ".sql"
	if !draftName.MatchString(name) {
		return "", errDraftName
	}
	settings, err := a.Settings()
	return filepath.Join(settings.DraftFolder, name), err
}

// SaveDraft replaces one .sql file only after the new contents are written.
func (a *App) SaveDraft(d Draft) error {
	path, err := a.draftPath(d.ID, d.ProfileID)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return profiles.WriteFile(path, func(w io.Writer) error {
		_, e := io.WriteString(w, d.SQL)
		return e
	})
}

// DeleteDraft removes the autosave only when its tab is explicitly discarded.
func (a *App) DeleteDraft(id, profileID string) error {
	path, err := a.draftPath(id, profileID)
	if err != nil {
		return err
	}
	if err = os.Remove(path); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
