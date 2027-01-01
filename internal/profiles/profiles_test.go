package profiles_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/outofstack/rilo/internal/profiles"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func profile() profiles.Profile {
	p := profiles.New()
	p.Alias = "Local"
	p.Environment = "Local"
	p.Username = "postgres"
	p.Host = "127.0.0.1"
	return p
}

func TestVault(t *testing.T) {
	t.Parallel()
	keyring.MockInit()
	s := profiles.Store{Dir: t.TempDir()}
	p := profile()
	p.Remember = true
	if err := s.Save(p, "secret-value"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, "profiles.json"))
	if err != nil || strings.Contains(string(data), "secret-value") {
		t.Fatal("unsafe profile persistence", err)
	}
	if target, err := s.Resolve(p, ""); err != nil || target.Password != "secret-value" {
		t.Fatal("remembered password missing", err)
	}
	list, readErr := s.List()
	if readErr != nil || len(list) != 1 || list[0] != p {
		t.Fatal("profile did not round-trip", readErr)
	}
	other := p
	other.TLS = false
	if _, err := s.Resolve(other, ""); err == nil {
		t.Fatal("secret reused after disabling TLS")
	}
	other = p
	other.Host = "localhost"
	if _, err := s.Resolve(other, ""); err == nil {
		t.Fatal("secret reused on a modified endpoint")
	}
	if err := s.Delete(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := keyring.Get("Rilo", p.ID); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatal("secret retained", err)
	}
}

func TestOptionalProfileLabels(t *testing.T) {
	t.Parallel()
	s := profiles.Store{Dir: t.TempDir()}
	p := profiles.New()
	p.Host, p.Username = "127.0.0.1", "reader"
	if !p.TLS || !p.Guard {
		t.Fatal("expected TLS and read-only mode by default")
	}
	p.TLS = false
	if err := s.Save(p, ""); err != nil {
		t.Fatal(err)
	}
	other := p
	other.ID = profiles.New().ID
	other.Alias = "r/o · POSTGRES @ 127.0.0.1"
	if s.Save(other, "") == nil {
		t.Fatal("custom alias conflicts with the generated name")
	}
	other.Alias, other.Guard = "", false
	if err := s.Save(other, ""); err != nil {
		t.Fatalf("writable profile of the same database: %v", err)
	}
	other.Guard, other.Environment = true, "Local"
	if err := s.Save(other, ""); err != nil {
		t.Fatal(err)
	}
}

func TestProfilePolicy(t *testing.T) {
	t.Parallel()
	p := profile()
	p.Host = "db.example.org"
	p.TLS = false
	for _, env := range []string{"", "Local", "Test", "Prod"} {
		p.Environment = env
		if err := p.Validate(); err != nil {
			t.Fatalf("TLS off for %q: %v", env, err)
		}
	}
	p.Environment = "unknown"
	if p.Validate() == nil {
		t.Fatal("invalid environment")
	}
	p.Guard = false
	p.Environment = "Prod"
	if err := p.Validate(); err != nil {
		t.Fatal("read-only mode is optional", err)
	}
	s := profiles.Store{Dir: t.TempDir()}
	path, err := s.Advanced(p.ID, p.Engine)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Resolve(p, ""); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("ca_file = 'relative'"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Resolve(p, ""); err != nil {
		t.Fatal("TLS off should ignore ca_file", err)
	}
	p.TLS = true
	if _, err = s.Resolve(p, ""); err == nil {
		t.Fatal("TLS on requires an absolute ca_file")
	}
	if err = os.WriteFile(path, []byte("idle_timeout_minutes=0"), 0600); err != nil {
		t.Fatal(err)
	}
	if target, e := s.Resolve(p, ""); e != nil || target.IdleMinutes != 0 {
		t.Fatal("cannot disable idle timeout", e)
	}
	for _, setting := range []string{"password = 'secret-value'", "query_timeout_seconds=0", "idle_timeout_minutes=-1", "idle_timeout_minutes=1441", "host='changed'", "[postgres]\nsearch_path='secret-value'"} {
		if err = os.WriteFile(path, []byte(setting), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = s.Resolve(p, ""); err == nil || strings.Contains(err.Error(), "secret-value") {
			t.Fatal("expected redacted config error", err)
		}
	}
}

func Test_Advanced_SQLite(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := profiles.Store{Dir: dir}
	p := profiles.Profile{ID: profiles.New().ID, Engine: profiles.SQLite, Database: filepath.Join(dir, "shop.db")}
	defaults, err := s.Resolve(p, "")
	if err != nil {
		t.Fatal(err)
	}
	path, err := s.Advanced(p.ID, p.Engine)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil || strings.Contains(string(data), "postgres") || strings.Contains(string(data), "ca_file") {
		t.Fatalf("server settings in a SQLite file: %s %v", data, err)
	}
	target, err := s.Resolve(p, "")
	if err != nil || target.IdleMinutes != defaults.IdleMinutes || target.ConnectTimeout() != defaults.ConnectTimeout() || target.QueryTimeout() != defaults.QueryTimeout() {
		t.Fatal("the untouched file changes the defaults", err)
	}
}

func Test_Advanced_ClickHouse(t *testing.T) {
	t.Parallel()
	s := profiles.Store{Dir: t.TempDir()}
	p := profile()
	p.Engine = profiles.ClickHouse
	path, err := s.Advanced(p.ID, p.Engine)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil || strings.Contains(string(data), "postgres") || !strings.Contains(string(data), "ca_file") {
		t.Fatalf("wrong settings for ClickHouse: %s %v", data, err)
	}
	if _, err = s.Resolve(p, ""); err != nil {
		t.Fatal(err)
	}
}

func Test_MongoDB(t *testing.T) {
	t.Parallel()
	s := profiles.Store{Dir: t.TempDir()}
	p := profile()
	p.Engine, p.Username = profiles.MongoDB, ""
	if err := p.Validate(); err != nil {
		t.Fatal("a server without access control needs no username", err)
	}
	if strings.Contains(p.Address(), "@") {
		t.Fatal(p.Address())
	}
	if _, err := s.Advanced(p.ID, p.Engine); err != nil {
		t.Fatal(err)
	}
	target, err := s.Resolve(p, "")
	if err != nil || target.MongoDB.AuthSource != "admin" || target.MongoDB.ReplicaSet != "" || target.MongoDB.SRV {
		t.Fatalf("wrong defaults: %+v %v", target.MongoDB, err)
	}
	p.Engine = profiles.ClickHouse
	if p.Validate() == nil {
		t.Fatal("ClickHouse needs a username")
	}
}

func Test_Cassandra(t *testing.T) {
	t.Parallel()
	s := profiles.Store{Dir: t.TempDir()}
	for _, engine := range []string{profiles.Cassandra, profiles.ScyllaDB} {
		p := profile()
		p.Engine, p.Username = engine, ""
		if err := p.Validate(); err != nil {
			t.Fatal("a server without access control needs no username", err)
		}
		if _, err := s.Advanced(p.ID, p.Engine); err != nil {
			t.Fatal(err)
		}
		target, err := s.Resolve(p, "")
		if err != nil || target.Cassandra.Consistency != "LOCAL_QUORUM" {
			t.Fatalf("wrong defaults: %+v %v", target.Cassandra, err)
		}
	}
}

func Test_Redis(t *testing.T) {
	t.Parallel()
	s := profiles.Store{Dir: t.TempDir()}
	p := profile()
	p.Engine, p.Username = profiles.Redis, ""
	for database, valid := range map[string]bool{"0": true, "db12": true, "": false, "cache": false, "-1": false} {
		p.Database = database
		if err := p.Validate(); (err == nil) != valid {
			t.Fatalf("database %q: %v", database, err)
		}
	}
	p.Database = "db0"
	if _, err := s.Advanced(p.ID, p.Engine); err != nil {
		t.Fatal(err)
	}
	target, err := s.Resolve(p, "")
	if err != nil || target.Redis.KeyPattern != "*" {
		t.Fatalf("wrong defaults: %+v %v", target.Redis, err)
	}
}

func Test_Move(t *testing.T) {
	t.Parallel()
	s := profiles.Store{Dir: t.TempDir()}
	ids := map[string]string{}
	for _, name := range []string{"a", "b", "c"} {
		p := profile()
		p.Alias, ids[name] = name, p.ID
		if err := s.Save(p, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []struct {
		name string
		to   int
		want string
	}{{"a", 2, "bca"}, {"a", 0, "abc"}, {"b", 1, "abc"}, {"b", 9, "acb"}, {"c", -1, "cab"}} {
		if err := s.Move(ids[step.name], step.to); err != nil {
			t.Fatal(err)
		}
		list, err := s.List()
		if err != nil {
			t.Fatal(err)
		}
		var names strings.Builder
		for _, p := range list {
			names.WriteString(p.Alias)
		}
		if got := names.String(); got != step.want {
			t.Fatalf("move %s to %d: got %s, want %s", step.name, step.to, got, step.want)
		}
	}
	if s.Move(profiles.New().ID, 0) == nil {
		t.Fatal("moved an unknown profile")
	}
}

func Test_Validate_SQLite(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "shop.db")
	p := profiles.Profile{ID: profiles.New().ID, Engine: profiles.SQLite, Database: file}
	if err := p.Validate(); err != nil {
		t.Fatal("a file needs no host or username", err)
	}
	p.Database = "shop.db"
	if p.Validate() == nil {
		t.Fatal("relative path accepted")
	}
	p.Database, p.Engine = file, "oracle"
	if p.Validate() == nil {
		t.Fatal("unknown engine accepted")
	}
}

func Test_WriteFile_Cancelled(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "rows.csv")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0600))
	ctx, cancel := context.WithCancel(t.Context())
	// The new contents are complete, but the file is not in place yet.
	err := profiles.WriteFile(ctx, path, func(w io.Writer) error {
		_, e := io.WriteString(w, "new")
		cancel()
		return e
	})
	require.ErrorIs(t, err, context.Canceled)
	data, err := os.ReadFile(path) //nolint:gosec // A temporary folder of the test.
	require.NoError(t, err)
	require.Equal(t, "old", string(data))
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, files, 1)
}
