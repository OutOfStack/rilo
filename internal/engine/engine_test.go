package engine_test

import (
	"testing"

	"github.com/outofstack/rilo/internal/engine"
	"github.com/stretchr/testify/require"
)

func Test_Sink_Limit(t *testing.T) {
	t.Parallel()
	page := engine.NewPage(1000, 500)
	for sql, want := range map[string]string{
		"SELECT 1 FROM a":                      "SELECT 1 FROM a\nLIMIT 1501",
		"select 1\nfrom a ;\n; ":               "select 1\nfrom a\nLIMIT 1501",
		"SELECT 1 FROM a -- all":               "SELECT 1 FROM a -- all\nLIMIT 1501",
		"-- a\n/* b\n */ SELECT 1 FROM a":      "-- a\n/* b\n */ SELECT 1 FROM a\nLIMIT 1501",
		"WITH a AS (SELECT 1) SELECT * FROM a": "WITH a AS (SELECT 1) SELECT * FROM a\nLIMIT 1501",
		"SELECT unlimited FROM forms":          "SELECT unlimited FROM forms\nLIMIT 1501",
	} {
		require.Equal(t, want, page.Limit(sql))
		require.True(t, page.Limited(want))
	}
	for _, sql := range []string{
		"", "SHOW tables FROM a", "EXPLAIN SELECT 1 FROM a", "INSERT INTO a SELECT 1 FROM b", "-- SELECT 1 FROM a", "selected from a",
		"SELECT EXPORT_OBJECTS('', 'a')", "SELECT F('from', 'it''s from') AS \"from\" /* from\n */ -- from", "SELECT 1 FROM a; DELETE FROM a", "SELECT 1 FROM a limit 5", "SELECT TOP 5 b FROM a", "SELECT 1 FROM a UNION SELECT 1 FROM b",
		"SELECT 1 FROM a EXCEPT SELECT 1 FROM b", "SELECT 1 FROM a INTERSECT SELECT 1 FROM b", "SELECT 1 FROM a OFFSET 2",
		"SELECT 1 FROM a FETCH FIRST ROW ONLY", "SELECT * INTO b FROM a", "SELECT * FROM a FOR UPDATE",
		"SELECT 1 FROM a SETTINGS max_threads = 1", "SELECT 1 FROM a FORMAT JSON",
		"WITH x AS (DELETE FROM a RETURNING *) SELECT * FROM x", "WITH x AS (SELECT 1 FROM a) UPDATE a SET b = 1",
	} {
		require.Equal(t, sql, page.Limit(sql))
		require.False(t, page.Limited(sql))
	}
	require.False(t, page.Limited("SELECT 1 FROM a UNION ALL SELECT 1 FROM b\nLIMIT 1501"), "only Limit itself knows that it is safe")
	all := engine.NewStream(func(*engine.Result, []*string) bool { return true })
	require.Equal(t, "SELECT 1 FROM a", all.Limit("SELECT 1 FROM a"), "an export needs every row")
}
