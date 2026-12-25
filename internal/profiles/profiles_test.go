package profiles_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/outofstack/rilo/internal/profiles"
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
	other := p
	other.Host = "localhost"
	if _, err := s.Resolve(other, ""); err == nil {
		t.Fatal("secret reused on a modified endpoint")
	}
	if err := s.Delete(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := keyring.Get("Rilo", p.ID); err != keyring.ErrNotFound {
		t.Fatal("secret retained", err)
	}
}

func TestProfilePolicy(t *testing.T) {
	p := profile()
	p.TLS = false
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	p.Host = "db.example.org"
	if p.Validate() == nil {
		t.Fatal("plaintext remote")
	}
	p.TLS = true
	p.Guard = false
	p.Environment = "Prod"
	if p.Validate() == nil {
		t.Fatal("unguarded prod")
	}
	s := profiles.Store{Dir: t.TempDir()}
	p.Guard = true
	path, err := s.Advanced(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Resolve(p, ""); err != nil {
		t.Fatal(err)
	}
	for _, setting := range []string{"password = 'secret-value'", "query_timeout_seconds=0", "host='changed'", "[postgres]\nsearch_path='secret-value'"} {
		if err = os.WriteFile(path, []byte(setting), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err = s.Resolve(p, ""); err == nil || strings.Contains(err.Error(), "secret-value") {
			t.Fatal("expected redacted config error", err)
		}
	}
}
