package profiles

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pelletier/go-toml/v2"
	"github.com/zalando/go-keyring"
)

type Profile struct {
	ID          string
	Alias       string
	Environment string
	Host        string
	Port        uint16
	Database    string
	Username    string
	TLS         bool
	Guard       bool
	Remember    bool
}

type Options struct {
	ConnectSeconds int    `toml:"connect_timeout_seconds"`
	QuerySeconds   int    `toml:"query_timeout_seconds"`
	CAFile         string `toml:"ca_file"`
	Postgres       struct {
		Application string   `toml:"application_name"`
		SearchPath  []string `toml:"search_path"`
	} `toml:"postgres"`
}

type Target struct {
	Profile
	Options
	CA       []byte
	Password string
}

func (t Target) ConnectTimeout() time.Duration { return time.Duration(t.ConnectSeconds) * time.Second }
func (t Target) QueryTimeout() time.Duration   { return time.Duration(t.QuerySeconds) * time.Second }

func New() Profile {
	return Profile{ID: rand.Text(), Port: 5432, Database: "postgres", TLS: true, Guard: true}
}

func validID(id string) bool {
	if len(id) != 26 {
		return false
	}
	for _, r := range id {
		if !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7') {
			return false
		}
	}
	return true
}

func (p Profile) Validate() error {
	if !validID(p.ID) {
		return errors.New("invalid connection ID")
	}
	for _, v := range []string{p.Host, p.Database, p.Username, p.Alias} {
		if strings.TrimSpace(v) == "" || strings.ContainsAny(v, "\x00\n\r") {
			return errors.New("enter an alias, host, database and username")
		}
	}
	if p.Port == 0 || strings.ContainsAny(p.Host, " /\\,\t@?#") {
		return errors.New("use a hostname or IP address and a valid port")
	}
	switch p.Environment {
	case "Local", "Test":
	case "Prod":
		if !p.Guard {
			return errors.New("production connections require the write guard")
		}
	default:
		return errors.New("choose Local, Test or Prod")
	}
	ip, _ := netip.ParseAddr(p.Host)
	if !p.TLS && (p.Environment != "Local" || !ip.IsLoopback()) {
		return errors.New("plaintext requires Local and a loopback IP such as 127.0.0.1")
	}
	return nil
}

type Store struct{ Dir string }

func (s Store) List() ([]Profile, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir, "profiles.json"))
	if errors.Is(err, os.ErrNotExist) {
		return []Profile{}, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Profile
	if err = json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("read profiles: %w", err)
	}
	return list, nil
}

func (s Store) write(list []Profile) error {
	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Dir, "profiles-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(list)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(s.Dir, "profiles.json"))
}

const template = `connect_timeout_seconds = 8
query_timeout_seconds = 60
# ca_file = "/path/to/your-ca.pem"

[postgres]
application_name = "Rilo"
# search_path = ["public", "billing"]
`

func (s Store) Advanced(id string) (string, error) {
	if !validID(id) {
		return "", errors.New("invalid connection ID")
	}
	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		return "", err
	}
	path := filepath.Join(s.Dir, id+".toml")
	f, e := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if errors.Is(e, os.ErrExist) {
		return path, nil
	}
	if e != nil {
		return "", e
	}
	_, e = f.WriteString(template)
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	return path, e
}

func (s Store) resolve(p Profile) (Target, error) {
	t := Target{Profile: p}
	if err := p.Validate(); err != nil {
		return t, err
	}
	// The template holds the defaults.
	if err := toml.Unmarshal([]byte(template), &t.Options); err != nil {
		return t, err
	}
	path := filepath.Join(s.Dir, p.ID+".toml")
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return t, err
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&t.Options); err != nil {
		var parse *toml.DecodeError
		if errors.As(err, &parse) {
			line, _ := parse.Position()
			return t, fmt.Errorf("%s line %d: invalid TOML", path, line)
		}
		return t, fmt.Errorf("%s: check for unknown or invalid settings", path)
	}
	if t.ConnectSeconds < 1 || t.ConnectSeconds > 60 || t.QuerySeconds < 1 || t.QuerySeconds > 3600 {
		return t, errors.New("connect timeout must be 1–60 seconds and query timeout 1–3600 seconds")
	}
	if strings.ContainsRune(t.Postgres.Application, 0) {
		return t, errors.New("invalid application name")
	}
	for _, part := range t.Postgres.SearchPath {
		if part == "" || strings.ContainsRune(part, 0) {
			return t, errors.New("invalid search path")
		}
	}
	if t.CAFile != "" {
		if !t.TLS || !filepath.IsAbs(t.CAFile) {
			return t, errors.New("ca_file requires TLS and an absolute path")
		}
		t.CA, err = os.ReadFile(t.CAFile)
		if err != nil {
			return t, err
		}
	}
	return t, nil
}

func (t Target) SearchPath() string {
	names := make([]string, len(t.Postgres.SearchPath))
	for i, s := range t.Postgres.SearchPath {
		names[i] = pgx.Identifier{s}.Sanitize()
	}
	return strings.Join(names, ",")
}

// Keep the approved identity inside the vault, separate from editable profiles.
type secret struct{ Binding, Password string }

func (t Target) binding() string {
	digest := sha256.Sum256(t.CA)
	data, _ := json.Marshal([]any{t.ID, t.Host, t.Port, t.Database, t.Username, t.Environment, t.TLS, hex.EncodeToString(digest[:])})
	return string(data)
}

func (s Store) Resolve(p Profile, password string) (Target, error) {
	t, err := s.resolve(p)
	if err != nil {
		return t, err
	}
	if strings.ContainsRune(password, 0) {
		return t, errors.New("invalid password")
	}
	if p.Remember && password == "" {
		raw, e := keyring.Get("Rilo", p.ID)
		var saved secret
		if e != nil || json.Unmarshal([]byte(raw), &saved) != nil || saved.Binding != t.binding() {
			return t, errors.New("enter the password for this target or turn off Remember")
		}
		password = saved.Password
	}
	t.Password = password
	return t, nil
}

func forget(id string) error {
	err := keyring.Delete("Rilo", id)
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return errors.New("could not delete the saved password from the OS vault")
	}
	return nil
}

func (s Store) Save(p Profile, password string) error {
	t, err := s.Resolve(p, password)
	if err != nil {
		return err
	}
	list, err := s.List()
	if err != nil {
		return err
	}
	index := -1
	for i, v := range list {
		if v.ID == p.ID {
			index = i
		} else if strings.EqualFold(strings.TrimSpace(v.Alias), strings.TrimSpace(p.Alias)) {
			return errors.New("choose a unique alias")
		}
	}

	var change *secret
	if p.Remember && password != "" {
		change = &secret{t.binding(), t.Password}
	}
	wasRemembered := index >= 0 && list[index].Remember
	if index < 0 {
		list = append(list, p)
	} else {
		list[index] = p
	}
	if change != nil || wasRemembered && !p.Remember {
		return s.updateSecret(p.ID, change, list)
	}
	return s.write(list)
}

// Restore the vault if persisting metadata fails after an edit.
func (s Store) updateSecret(id string, next *secret, list []Profile) error {
	old, err := keyring.Get("Rilo", id)
	missing := errors.Is(err, keyring.ErrNotFound)
	if err != nil && !missing {
		return errors.New("OS vault unavailable")
	}
	if next == nil {
		if err := forget(id); err != nil {
			return err
		}
	} else {
		data, _ := json.Marshal(next)
		if err := keyring.Set("Rilo", id, string(data)); err != nil {
			return errors.New("could not save password. Turn off Remember to continue")
		}
	}
	if err := s.write(list); err != nil {
		var restore error
		if missing {
			restore = forget(id)
		} else {
			restore = keyring.Set("Rilo", id, old)
		}
		if restore != nil {
			return fmt.Errorf("could not restore the OS vault after a profile error: %w", err)
		}
		return err
	}
	return nil
}

func (s Store) Delete(id string) error {
	if !validID(id) {
		return errors.New("invalid connection ID")
	}
	list, err := s.List()
	if err != nil {
		return err
	}
	for i, v := range list {
		if v.ID == id {
			// Leave hand-edited TOML intact.
			list = append(list[:i], list[i+1:]...)
			if v.Remember {
				return s.updateSecret(id, nil, list)
			}
			return s.write(list)
		}
	}
	return errors.New("profile not found")
}
