package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/outofstack/rilo/internal/app"
	"github.com/outofstack/rilo/internal/profiles"
	"github.com/stretchr/testify/require"
)

func Test_DraftsDirty_IgnoresLateCalls(t *testing.T) {
	t.Parallel()
	a := app.New(profiles.Store{Dir: t.TempDir()})
	// Autosave finished as call 1, but an edit sent as call 2 arrived first.
	a.DraftsDirty(true, 2)
	a.DraftsDirty(false, 1)
	if !app.DraftsPendingForTest(a) {
		t.Fatal("a late call hid an unsaved edit")
	}
	a.DraftsDirty(false, 3)
	if app.DraftsPendingForTest(a) {
		t.Fatal("drafts are saved")
	}
}

func TestDrafts(t *testing.T) {
	t.Parallel()
	store := profiles.Store{Dir: t.TempDir()}
	a := app.New(store)
	p := profiles.New()
	d := app.Draft{ID: "1700000000000-42", ProfileID: p.ID, SQL: "select 1"}
	if err := a.SaveDraft(d); err != nil {
		t.Fatal(err)
	}
	d.SQL = "select 'π';\n-- next\n"
	if err := a.SaveDraft(d); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(store.Dir, "drafts", d.ID+"_"+d.ProfileID+".sql"))
	if err != nil || string(data) != d.SQL {
		t.Fatal("expected plain SQL", err)
	}
	restored, err := app.New(store).Drafts()
	if err != nil || len(restored.Drafts) != 1 || restored.Drafts[0] != d {
		t.Fatal("restore", restored, err)
	}
	// The name of a tab becomes part of its file name.
	for _, title := range []string{`A/B: "50%" <c>\d|e?*`, "Отчёт за май.", strings.Repeat("я", 90), ""} {
		d.Title = title
		if err = a.SaveDraft(d); err != nil {
			t.Fatal(title, err)
		}
		files, _ := os.ReadDir(filepath.Join(store.Dir, "drafts"))
		restored, err = a.Drafts()
		if err != nil || len(files) != 1 || len(restored.Drafts) != 1 || restored.Drafts[0] != d {
			t.Fatal("renamed", files, restored, err)
		}
	}
	d.Title = "last"
	if err = a.SaveDraft(d); err != nil {
		t.Fatal(err)
	}
	if a.SaveDraft(app.Draft{ID: "../" + d.ID, ProfileID: p.ID}) == nil || a.DeleteDraft(d.ID, "../"+p.ID) == nil {
		t.Fatal("accepted invalid path")
	}
	if err = a.DeleteDraft(d.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if restored, err = a.Drafts(); err != nil || len(restored.Drafts) != 0 {
		t.Fatal("closed tab reopened", err)
	}
}

func Test_ClosedDrafts(t *testing.T) {
	t.Parallel()
	store := profiles.Store{Dir: t.TempDir()}
	a := app.New(store)
	profileID := profiles.New().ID
	first := app.Draft{ID: "1700000000000-1", ProfileID: profileID, SQL: "select 1"}
	second := app.Draft{ID: "1700000000000-2", ProfileID: profileID, Title: "Sales", SQL: "select 2"}
	list := func() []app.Draft {
		t.Helper()
		closed, err := a.ClosedDrafts()
		require.NoError(t, err)
		require.Empty(t, closed.Unreadable)
		drafts := make([]app.Draft, len(closed.Drafts))
		for i, c := range closed.Drafts {
			require.WithinDuration(t, time.Now(), time.UnixMilli(c.Closed), 2*time.Hour)
			c.Closed = 0
			drafts[i] = c
		}
		return drafts
	}
	opened := func() []app.Draft {
		t.Helper()
		saved, err := a.Drafts()
		require.NoError(t, err)
		return saved.Drafts
	}
	require.Empty(t, list())
	require.NoError(t, a.SaveDraft(first))
	// The text can be newer than its file, and the second tab was never saved.
	first.SQL = "select 10"
	require.NoError(t, a.CloseDraft(first))
	require.NoError(t, a.CloseDraft(second))
	require.Empty(t, opened(), "a closed tab must not return after a restart")
	folder := filepath.Join(store.Dir, "drafts", "closed")
	hourAgo := time.Now().Add(-time.Hour)
	require.NoError(t, os.Chtimes(filepath.Join(folder, first.ID+"_"+profileID+".sql"), hourAgo, hourAgo))
	require.Equal(t, []app.Draft{second, first}, list())

	require.NoError(t, a.ReopenDraft(first.ID, profileID))
	require.Equal(t, []app.Draft{first}, opened())
	require.Equal(t, []app.Draft{second}, list())
	require.ErrorContains(t, a.ReopenDraft(first.ID, profileID), "no longer exists")
	require.Error(t, a.CloseDraft(app.Draft{ID: "../" + first.ID, ProfileID: profileID}))
	require.Error(t, a.DeleteClosedDraft("../"+first.ID, profileID))
	require.NoError(t, a.CloseDraft(first))

	// Closed tabs follow the folder and keep their order.
	require.NoError(t, os.Chtimes(filepath.Join(folder, first.ID+"_"+profileID+".sql"), hourAgo, hourAgo))
	settings, err := a.Settings()
	require.NoError(t, err)
	settings.DraftFolder = t.TempDir()
	app.ChooseFolderForTest(a, settings.DraftFolder)
	_, err = a.ChooseDraftFolder()
	require.NoError(t, err)
	require.NoError(t, a.SaveSettings(settings))
	require.Equal(t, []app.Draft{second, first}, list())
	require.NoError(t, a.DeleteClosedDraft(second.ID, profileID))
	require.Equal(t, []app.Draft{first}, list())
	require.FileExists(t, filepath.Join(folder, second.ID+"_"+profileID+"_Sales.sql"), "the old folder stays as it was")
}

func Test_ClosedDrafts_KeepNewestText(t *testing.T) {
	t.Parallel()
	a := app.New(profiles.Store{Dir: t.TempDir()})
	d := app.Draft{ID: "1700000000000-1", ProfileID: profiles.New().ID, Title: "Old", SQL: "old"}
	texts := func(saved app.SavedDrafts, err error) []string {
		t.Helper()
		require.NoError(t, err)
		list := make([]string, 0, len(saved.Drafts))
		for _, draft := range saved.Drafts {
			list = append(list, draft.Title+": "+draft.SQL)
		}
		return list
	}
	move := func(folder string) {
		t.Helper()
		settings, err := a.Settings()
		require.NoError(t, err)
		settings.DraftFolder = folder
		app.ChooseFolderForTest(a, folder)
		_, err = a.ChooseDraftFolder()
		require.NoError(t, err)
		require.NoError(t, a.SaveSettings(settings))
	}
	settings, err := a.Settings()
	require.NoError(t, err)
	first, second := settings.DraftFolder, t.TempDir()
	past := time.Now().Add(-time.Hour)

	// The first folder keeps an old copy, once closed and once open.
	for _, folder := range []string{"closed", ""} {
		d.Title, d.SQL = "Old", "old"
		if folder == "" {
			require.NoError(t, a.SaveDraft(d))
		} else {
			require.NoError(t, a.CloseDraft(d))
		}
		old := filepath.Join(first, folder, d.ID+"_"+d.ProfileID+"_Old.sql")
		require.NoError(t, os.Chtimes(old, past, past))
		move(second)
		d.Title, d.SQL = "New", "new"
		require.NoError(t, a.CloseDraft(d))
		move(first)
		require.Equal(t, []string{"New: new"}, texts(a.ClosedDrafts()), folder)
		require.Empty(t, texts(a.Drafts()), folder)
		require.NoError(t, a.DeleteClosedDraft(d.ID, d.ProfileID))
	}

	// A retry finishes the cleanup after an older file could not be removed.
	d.Title, d.SQL = "New", "new"
	require.NoError(t, a.CloseDraft(d))
	left := filepath.Join(first, d.ID+"_"+d.ProfileID+"_Old.sql")
	move(second)
	require.NoError(t, os.WriteFile(left, []byte("old"), 0600))
	require.NoError(t, os.Chtimes(left, past, past))
	move(first)
	require.NoFileExists(t, left)
	require.Equal(t, []string{"New: new"}, texts(a.ClosedDrafts()))
	require.NoError(t, a.DeleteClosedDraft(d.ID, d.ProfileID))
	move(second)
	require.NoError(t, a.DeleteClosedDraft(d.ID, d.ProfileID))
	move(first)

	// Windows sees one file in names that differ only in letter case.
	d.Title, d.SQL = "Old", "old"
	require.NoError(t, a.CloseDraft(d))
	old := filepath.Join(first, "closed", d.ID+"_"+d.ProfileID+"_Old.sql")
	require.NoError(t, os.Chtimes(old, past, past))
	move(second)
	d.Title, d.SQL = "OLD", "new"
	require.NoError(t, a.CloseDraft(d))
	move(first)
	kept := texts(a.ClosedDrafts())
	require.Len(t, kept, 1)
	require.Contains(t, kept[0], ": new")

	// A failed copy must not cost the older text. A folder with the name of the new file makes it fail.
	require.NoError(t, a.DeleteClosedDraft(d.ID, d.ProfileID))
	move(second)
	d.Title = "Blocked"
	require.NoError(t, a.CloseDraft(d))
	require.NoError(t, os.WriteFile(old, []byte("old"), 0600))
	require.NoError(t, os.Chtimes(old, past, past))
	blocked := filepath.Join(first, "closed", d.ID+"_"+d.ProfileID+"_Blocked.sql")
	require.NoError(t, os.MkdirAll(filepath.Join(blocked, "in use"), 0700))
	settings, err = a.Settings()
	require.NoError(t, err)
	settings.DraftFolder = first
	app.ChooseFolderForTest(a, first)
	_, err = a.ChooseDraftFolder()
	require.NoError(t, err)
	require.Error(t, a.SaveSettings(settings))
	require.FileExists(t, old)
	require.NoError(t, a.DeleteClosedDraft(d.ID, d.ProfileID))

	// Reopening must not replace the newer text of an open tab.
	d.Title = "New"
	require.NoError(t, a.CloseDraft(d))
	d.SQL = "newer"
	require.NoError(t, a.SaveDraft(d))
	require.ErrorContains(t, a.ReopenDraft(d.ID, d.ProfileID), "already open")
	require.Equal(t, []string{"New: newer"}, texts(a.Drafts()))
	d.Title = "Renamed"
	require.NoError(t, a.CloseDraft(d))
	require.Equal(t, []string{"Renamed: newer"}, texts(a.ClosedDrafts()), "a tab has one closed file")

	// A page must not choose the path.
	const escape = "_/../../escaped"
	for _, bad := range []app.Draft{
		{ID: d.ID, ProfileID: d.ProfileID + escape},
		{ID: d.ID + "_" + d.ProfileID + escape, ProfileID: d.ProfileID},
	} {
		require.Error(t, a.SaveDraft(bad))
		require.Error(t, a.CloseDraft(bad))
	}
}

func TestDraftFolder(t *testing.T) {
	t.Parallel()
	store := profiles.Store{Dir: t.TempDir()}
	a := app.New(store)
	settings, err := a.Settings()
	if err != nil || settings.DisconnectPrevious {
		t.Fatal(settings, err)
	}
	settings.DisconnectPrevious = true
	settings.Theme = "dark"
	settings.DraftFolder = t.TempDir()
	if a.SaveSettings(settings) == nil {
		t.Fatal("unapproved directory")
	}
	app.ChooseFolderForTest(a, settings.DraftFolder)
	if _, err = a.ChooseDraftFolder(); err != nil {
		t.Fatal(err)
	}
	if err = a.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	d := app.Draft{ID: "1700000000000-1", ProfileID: profiles.New().ID, SQL: "select 2"}
	if err = a.SaveDraft(d); err != nil {
		t.Fatal(err)
	}
	restarted := app.New(store)
	saved, err := restarted.Settings()
	if err != nil || saved != settings {
		t.Fatal(saved, err)
	}
	drafts, err := restarted.Drafts()
	if err != nil || len(drafts.Drafts) != 1 || drafts.Drafts[0] != d {
		t.Fatal(drafts, err)
	}
}
