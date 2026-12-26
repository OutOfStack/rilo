package app_test

import (
	"path/filepath"
	"syscall"
	"testing"

	"github.com/outofstack/rilo/internal/app"
	"github.com/outofstack/rilo/internal/profiles"
)

func Test_Drafts_SkipsLockedFile(t *testing.T) {
	t.Parallel()
	store := profiles.Store{Dir: t.TempDir()}
	a := app.New(store)
	profileID := profiles.New().ID
	for _, id := range []string{"1700000000000-1", "1700000000000-2"} {
		if err := a.SaveDraft(app.Draft{ID: id, ProfileID: profileID, SQL: "select 1"}); err != nil {
			t.Fatal(err)
		}
	}
	locked := "1700000000000-1_" + profileID + ".sql"
	name, err := syscall.UTF16PtrFromString(filepath.Join(store.Dir, "drafts", locked))
	if err != nil {
		t.Fatal(err)
	}
	// Sharing mode 0 blocks every other reader.
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(handle)
	saved, err := a.Drafts()
	if err != nil || len(saved.Drafts) != 1 || saved.Drafts[0].ID != "1700000000000-2" || len(saved.Unreadable) != 1 || saved.Unreadable[0] != locked {
		t.Fatal(saved, err)
	}
}
