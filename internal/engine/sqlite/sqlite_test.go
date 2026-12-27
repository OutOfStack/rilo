package sqlite_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/outofstack/rilo/internal/engine/sqlite"
	"github.com/outofstack/rilo/internal/profiles"
	"github.com/stretchr/testify/require"
)

// The statement checks would hide a writable file handle.
func Test_Connect_ReadOnly(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "data.db")
	require.NoError(t, os.WriteFile(path, nil, 0600))
	for _, guard := range []bool{true, false} {
		c, _, err := sqlite.Connect(t.Context(), profiles.Target{Engine: profiles.SQLite, Database: path, Guard: guard})
		require.NoError(t, err)
		require.Equal(t, guard, sqlite.ReadOnlyForTest(c))
		c.Close(t.Context())
	}
}
