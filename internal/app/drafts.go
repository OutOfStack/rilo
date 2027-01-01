package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/outofstack/rilo/internal/profiles"
)

// Draft contains only editor text, its stable tab and connection IDs, and the name of the tab if it has its own.
type Draft struct {
	ID        string
	ProfileID string
	Title     string
	SQL       string
	Closed    int64 // Milliseconds since 1970. Zero for an open tab.
}

// SavedDrafts lists the restored drafts and the files that could not be read.
type SavedDrafts struct {
	Drafts     []Draft
	Unreadable []string
}

// closedFolder is inside the folder of the open tabs. Rilo never deletes from it by itself.
const closedFolder = "closed"

var (
	draftName = regexp.MustCompile(`^([0-9]{13}-[0-9]{1,10})_([A-Z2-7]{26})(?:_(.+))?\.sql$`)
	// Windows does not allow these in a file name. The percent sign marks the replaced ones.
	unsafeTitle  = regexp.MustCompile(`[<>:"/\\|?*%\x00-\x1f]`)
	errDraftName = errors.New("invalid draft name")
	errDraftGone = errors.New("the SQL file of this tab no longer exists")
	errDraftOpen = errors.New("this tab is already open")
)

// maxTitle keeps the file name within the 255 bytes that file systems allow.
const maxTitle = 180

func (d Draft) fileName() string {
	name := d.ID + "_" + d.ProfileID
	title := unsafeTitle.ReplaceAllStringFunc(d.Title, func(s string) string { return fmt.Sprintf("%%%02X", s[0]) })
	if title != "" && len(title) <= maxTitle {
		name += "_" + title
	}
	return name + ".sql"
}

// Drafts restores open tabs in creation order without opening database sessions.
func (a *App) Drafts() (SavedDrafts, error) { return a.readDrafts("") }

// ClosedDrafts lists the closed tabs of every connection, the last one first.
func (a *App) ClosedDrafts() (SavedDrafts, error) {
	// ponytail: reads every file. Load the text on demand if thousands of tabs make this slow.
	closed, err := a.readDrafts(closedFolder)
	slices.SortStableFunc(closed.Drafts, func(a, b Draft) int { return cmp.Compare(b.Closed, a.Closed) })
	return closed, err
}

// draftFiles lists the drafts in a folder. A missing folder has none.
func draftFiles(dir string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(entries, func(entry os.DirEntry) bool {
		return !entry.Type().IsRegular() || !draftName.MatchString(entry.Name())
	}), nil
}

func (a *App) readDrafts(folder string) (SavedDrafts, error) {
	saved := SavedDrafts{Drafts: []Draft{}, Unreadable: []string{}}
	settings, err := a.Settings()
	if err != nil {
		return saved, err
	}
	dir := filepath.Join(settings.DraftFolder, folder)
	files, err := draftFiles(dir)
	if err != nil || len(files) == 0 {
		return saved, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return saved, err
	}
	defer func() { _ = root.Close() }()
	for _, entry := range files {
		data, e := root.ReadFile(entry.Name())
		if e != nil {
			// One locked file must not hide the other tabs.
			saved.Unreadable = append(saved.Unreadable, entry.Name())
			continue
		}
		parts := draftName.FindStringSubmatch(entry.Name())
		title, e := url.PathUnescape(parts[3])
		if e != nil {
			title = parts[3] // Someone renamed the file.
		}
		d := Draft{ID: parts[1], ProfileID: parts[2], Title: title, SQL: string(data)}
		if folder == closedFolder {
			if info, e := entry.Info(); e == nil {
				d.Closed = info.ModTime().UnixMilli()
			}
		}
		saved.Drafts = append(saved.Drafts, d)
	}
	return saved, nil
}

// draftPath returns the folder of the open tabs, or folder in it, and the file name of this tab.
// The name is empty if the tab has no file there.
func (a *App) draftPath(folder, id, profileID string) (dir, name string, err error) {
	// The IDs come from the page and must not hold a title, which could lead to another folder.
	if parts := draftName.FindStringSubmatch(id + "_" + profileID + ".sql"); parts == nil || parts[1] != id || parts[2] != profileID {
		return "", "", errDraftName
	}
	settings, err := a.Settings()
	if err != nil {
		return "", "", err
	}
	dir = filepath.Join(settings.DraftFolder, folder)
	files, err := draftFiles(dir)
	for _, entry := range files {
		if strings.HasPrefix(entry.Name(), id+"_"+profileID) {
			return dir, entry.Name(), nil
		}
	}
	return dir, "", err
}

// SaveDraft replaces one .sql file only after the new contents are written.
func (a *App) SaveDraft(d Draft) error { return a.writeDraft("", d) }

// CloseDraft keeps the text of a tab with the closed ones.
func (a *App) CloseDraft(d Draft) error {
	if err := a.writeDraft(closedFolder, d); err != nil {
		return err
	}
	return a.DeleteDraft(d.ID, d.ProfileID)
}

// ReopenDraft moves a closed tab back to the open ones.
func (a *App) ReopenDraft(id, profileID string) error {
	dir, name, err := a.draftPath(closedFolder, id, profileID)
	if err != nil {
		return err
	}
	if name == "" {
		return errDraftGone
	}
	// The open file can be newer, for example after closing the tab failed.
	if _, open, e := a.draftPath("", id, profileID); e != nil {
		return e
	} else if open != "" {
		return errDraftOpen
	}
	return os.Rename(filepath.Join(dir, name), filepath.Join(filepath.Dir(dir), name))
}

func (a *App) writeDraft(folder string, d Draft) error {
	dir, old, err := a.draftPath(folder, d.ID, d.ProfileID)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, d.fileName())
	// Rename first, so that a tab never has two files.
	if old != "" && old != d.fileName() {
		if err = os.Rename(filepath.Join(dir, old), path); err != nil {
			return err
		}
	}
	return profiles.WriteFile(context.Background(), path, func(w io.Writer) error {
		_, e := io.WriteString(w, d.SQL)
		return e
	})
}

// DeleteDraft removes the autosave of an open tab.
func (a *App) DeleteDraft(id, profileID string) error { return a.removeDraft("", id, profileID) }

// DeleteClosedDraft removes a closed tab for good.
func (a *App) DeleteClosedDraft(id, profileID string) error {
	return a.removeDraft(closedFolder, id, profileID)
}

func (a *App) removeDraft(folder, id, profileID string) error {
	dir, name, err := a.draftPath(folder, id, profileID)
	if err != nil || name == "" {
		return err
	}
	if err = os.Remove(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// copyClosed copies the closed tabs to another folder of drafts. That folder can hold the same tabs
// from an earlier use, open or closed, under another title. The newest text of a tab wins.
func copyClosed(from, to string) error {
	closed := filepath.Join(to, closedFolder)
	from = filepath.Join(from, closedFolder)
	files, err := draftFiles(from)
	if err != nil || len(files) == 0 {
		return err
	}
	if err = os.MkdirAll(closed, 0700); err != nil {
		return err
	}
	tabOf := func(name string) string { return strings.Join(draftName.FindStringSubmatch(name)[1:3], "_") }
	existing := map[string][]string{}
	for _, dir := range []string{to, closed} {
		entries, e := draftFiles(dir)
		if e != nil {
			return e
		}
		for _, entry := range entries {
			tab := tabOf(entry.Name())
			existing[tab] = append(existing[tab], filepath.Join(dir, entry.Name()))
		}
	}
	for _, entry := range files {
		source := filepath.Join(from, entry.Name())
		if err = replaceOlder(source, filepath.Join(closed, entry.Name()), existing[tabOf(entry.Name())]); err != nil {
			return err
		}
	}
	return nil
}

// replaceOlder copies a draft in place of older files of the same tab, unless one of them is newer.
// A file as new is the copy of an earlier try, which may not have removed the older ones.
func replaceOlder(from, to string, existing []string) error {
	source, err := os.Stat(from)
	if err != nil {
		return err
	}
	for _, path := range existing {
		info, e := os.Stat(path)
		if e != nil {
			return e
		}
		if info.ModTime().After(source.ModTime()) {
			return nil
		}
	}
	if err = copyDraft(from, to); err != nil {
		return err
	}
	copied, err := os.Stat(to)
	if err != nil {
		return err
	}
	for _, path := range existing {
		// Windows ignores letter case, so an old name can also be the new one.
		if info, e := os.Stat(path); e != nil || os.SameFile(info, copied) {
			continue
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

func copyDraft(from, to string) error {
	info, err := os.Stat(from)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(from) //nolint:gosec // The path is in the folder of the drafts.
	if err != nil {
		return err
	}
	if err = profiles.WriteFile(context.Background(), to, func(w io.Writer) error { _, e := w.Write(data); return e }); err != nil {
		return err
	}
	// The list shows this as the time of closing.
	return os.Chtimes(to, info.ModTime(), info.ModTime())
}
