package app_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/outofstack/rilo/internal/app"
	"github.com/outofstack/rilo/internal/profiles"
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
