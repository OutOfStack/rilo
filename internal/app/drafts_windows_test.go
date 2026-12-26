package app_test

import (
	"os"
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
	f, err := os.Open(filepath.Join(store.Dir, "drafts", locked)) //nolint:gosec // The path is in the test folder.
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	// Lock the contents. On CI, an administrator could still open a file that denied sharing.
	if ok, _, e := syscall.NewLazyDLL("kernel32.dll").NewProc("LockFile").Call(f.Fd(), 0, 0, 1, 0); ok == 0 {
		t.Fatal(e)
	}
	saved, err := a.Drafts()
	if err != nil || len(saved.Drafts) != 1 || saved.Drafts[0].ID != "1700000000000-2" || len(saved.Unreadable) != 1 || saved.Unreadable[0] != locked {
		t.Fatal(saved, err)
	}
}
