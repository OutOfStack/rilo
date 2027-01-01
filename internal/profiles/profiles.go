// Package profiles manages connection settings and OS vault credentials.
package profiles

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pelletier/go-toml/v2"
	"github.com/zalando/go-keyring"
)

var (
	errInvalidID        = errors.New("invalid connection ID")
	errRequiredFields   = errors.New("enter a host, database and username")
	errDatabaseFile     = errors.New("choose a database file with its full path")
	errEngine           = errors.New("unknown database engine")
	errEndpoint         = errors.New("use a hostname or IP address and a valid port")
	errEnvironment      = errors.New("choose Local, Test, Prod or leave the environment blank")
	errIdleTimeout      = errors.New("idle_timeout_minutes must be between 0 and 1440")
	errTimeoutRange     = errors.New("connect timeout must be 1–60 seconds and query timeout 1–3600 seconds")
	errApplicationName  = errors.New("invalid application name")
	errSearchPath       = errors.New("invalid search path")
	errCAFile           = errors.New("ca_file requires an absolute path")
	errInvalidCA        = errors.New("ca_file contains no valid PEM certificates")
	errPassword         = errors.New("invalid password")
	errPasswordRequired = errors.New("enter the password for this target or turn off Remember")
	errDeletePassword   = errors.New("could not delete the saved password from the OS vault")
	errDuplicateAlias   = errors.New("connection name already in use. Enter a different alias")
	errInvalidAlias     = errors.New("invalid connection alias")
	errVaultUnavailable = errors.New("OS vault unavailable")
	errSavePassword     = errors.New("could not save password. Turn off Remember to continue")
	errProfileNotFound  = errors.New("profile not found")
	errInvalidTOML      = errors.New("invalid TOML")
	errInvalidSettings  = errors.New("check for unknown or invalid settings")
	errDatabaseNumber   = errors.New("enter a database number, such as 0 or db0")
)

var databaseNumber = regexp.MustCompile(`^(db)?\d{1,9}$`)

const (
	// SQLite is the Engine of a profile whose Database is the path of a SQLite file.
	SQLite = "sqlite"
	// ClickHouse is the Engine of a profile whose Port is the HTTP port of a ClickHouse server.
	ClickHouse = "clickhouse"
	// MongoDB is the Engine of a profile for a MongoDB server. Its Username can be empty.
	MongoDB = "mongodb"
	// Cassandra is the Engine of a profile whose Database is a keyspace. Its Username can be empty.
	Cassandra = "cassandra"
	// ScyllaDB is the same as Cassandra under its own name.
	ScyllaDB = "scylladb"
	// Vertica is the Engine of a profile for a Vertica server.
	Vertica = "vertica"
	// Redis is the Engine of a profile whose Database is a number, such as 0 or db0. Its Username can be empty.
	Redis = "redis"
)

// Profile holds connection settings that can be stored outside the credential vault.
// An empty Engine is PostgreSQL.
type Profile struct {
	ID          string
	Engine      string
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

// Options contains the settings accepted in a profile’s advanced TOML file.
type Options struct {
	IdleMinutes    int    `toml:"idle_timeout_minutes"`
	ConnectSeconds int    `toml:"connect_timeout_seconds"`
	QuerySeconds   int    `toml:"query_timeout_seconds"`
	CAFile         string `toml:"ca_file"`
	Postgres       struct {
		Application string   `toml:"application_name"`
		SearchPath  []string `toml:"search_path"`
	} `toml:"postgres"`
	MongoDB struct {
		AuthSource string `toml:"auth_source"`
		ReplicaSet string `toml:"replica_set"`
		SRV        bool   `toml:"srv"`
	} `toml:"mongodb"`
	Cassandra struct {
		Consistency string `toml:"consistency"`
	} `toml:"cassandra"`
	Redis struct {
		KeyPattern string `toml:"key_pattern"`
	} `toml:"redis"`
}

// Target is a resolved connection, including secrets. Keep it in the Go backend.
type Target struct {
	Profile
	Options
	CA       []byte
	Password string
}

// ConnectTimeout bounds connection establishment and identity verification.
func (t Target) ConnectTimeout() time.Duration { return time.Duration(t.ConnectSeconds) * time.Second }

// QueryTimeout bounds one query or one CSV import batch.
func (t Target) QueryTimeout() time.Duration { return time.Duration(t.QuerySeconds) * time.Second }

// New creates a profile with TLS and write protection enabled.
func New() Profile {
	return Profile{ID: rand.Text(), Port: 5432, Database: "postgres", TLS: true, Guard: true}
}

func validID(id string) bool {
	if len(id) != 26 {
		return false
	}
	for _, r := range id {
		if (r < 'A' || r > 'Z') && (r < '2' || r > '7') {
			return false
		}
	}
	return true
}

// name matches the name the interface shows. A blank alias follows the profile's settings.
func (p Profile) name() string {
	if alias := strings.TrimSpace(p.Alias); alias != "" {
		return alias
	}
	name := p.Database + " @ " + p.Host
	if engines[p.Engine].file {
		name = filepath.Base(p.Database)
	}
	if p.Guard {
		name = "R/O · " + name
	}
	if p.Environment != "" {
		return p.Environment + " · " + name
	}
	return name
}

// Validate checks the endpoint and the environment label.
func (p Profile) Validate() error {
	if !validID(p.ID) {
		return errInvalidID
	}
	if strings.ContainsAny(p.Alias, "\x00\n\r") {
		return errInvalidAlias
	}
	switch p.Environment {
	case "", "Local", "Test", "Prod":
	default:
		return errEnvironment
	}
	e, ok := engines[p.Engine]
	if !ok {
		return errEngine
	}
	if !e.file {
		if err := p.validateServer(e.anonymous); err != nil {
			return err
		}
		if e.numbered && !databaseNumber.MatchString(p.Database) {
			return errDatabaseNumber
		}
		return nil
	}
	if !filepath.IsAbs(p.Database) || strings.ContainsAny(p.Database, "\x00\n\r") {
		return errDatabaseFile
	}
	return nil
}

func (p Profile) validateServer(anonymous bool) error {
	required := []string{p.Host, p.Database}
	if p.Username != "" || !anonymous {
		required = append(required, p.Username)
	}
	for _, v := range required {
		if strings.TrimSpace(v) == "" || strings.ContainsAny(v, "\x00\n\r") {
			return errRequiredFields
		}
	}
	if p.Port == 0 || strings.ContainsAny(p.Host, " /\\,\t@?#") {
		return errEndpoint
	}
	return nil
}

// Address names the target for messages.
func (p Profile) Address() string {
	if engines[p.Engine].file {
		return p.Database
	}
	address := fmt.Sprintf("%s:%d / %s", p.Host, p.Port, p.Database)
	if p.Username != "" {
		address = p.Username + " @ " + address
	}
	return address
}

// Store persists profiles under Dir and keeps remembered passwords in the OS vault.
type Store struct{ Dir string }

// List reads saved profiles without resolving their passwords.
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
	return WriteFile(context.Background(), filepath.Join(s.Dir, "profiles.json"), func(w io.Writer) error { return json.MarshalWrite(w, list) })
}

// WriteFile replaces path only after the new contents are complete, and not if ctx has ended by then.
func WriteFile(ctx context.Context, path string, write func(io.Writer) error) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".rilo-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	err = write(file)
	if err == nil {
		// Without this, a power loss after the rename could leave an empty file.
		err = file.Sync()
	}
	if e := file.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = ctx.Err() // Saving a large file takes a while.
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

const timeouts = `connect_timeout_seconds = 8
query_timeout_seconds = 60
# Set to 0 to keep idle connections open.
idle_timeout_minutes = 30
`

const sqliteTemplate = "# Also limits the wait for a file that another program has locked.\n" + timeouts

const serverTemplate = timeouts + `# ca_file = "/path/to/your-ca.pem"
`

const template = serverTemplate + `
[postgres]
application_name = "Rilo"
# search_path = ["public", "billing"]
`

const mongodbSection = `
[mongodb]
# The database that stores the user.
auth_source = "admin"
# Set this to follow the primary of a replica set. Rilo then connects to the members by their own addresses.
# replica_set = "rs0"
# Set this for a host with SRV records, such as MongoDB Atlas. The port is then ignored.
# srv = true
`

const cassandraTemplate = serverTemplate + `
[cassandra]
# How many replicas must answer, for example ONE, LOCAL_QUORUM or ALL.
consistency = "LOCAL_QUORUM"
`

const redisTemplate = serverTemplate + `
[redis]
# Objects lists the keys that match this pattern, for example "user:*".
key_pattern = "*"
`

// engines holds what a profile needs to know about each value of Engine.
var engines = map[string]struct {
	template  string // The advanced file, which also holds the defaults.
	file      bool   // Database is the path of a local file.
	anonymous bool   // The server may have no access control, so Username can be empty.
	numbered  bool   // Database is a number.
}{
	"":         {template: template},
	SQLite:     {template: sqliteTemplate, file: true},
	ClickHouse: {template: serverTemplate},
	MongoDB:    {template: serverTemplate + mongodbSection, anonymous: true},
	Cassandra:  {template: cassandraTemplate, anonymous: true},
	ScyllaDB:   {template: cassandraTemplate, anonymous: true},
	Vertica:    {template: serverTemplate},
	Redis:      {template: redisTemplate, anonymous: true, numbered: true},
}

// Advanced creates the engine's TOML template on first use and returns its path.
func (s Store) Advanced(id, engine string) (string, error) {
	if !validID(id) {
		return "", errInvalidID
	}
	if err := os.MkdirAll(s.Dir, 0700); err != nil {
		return "", err
	}
	path := filepath.Join(s.Dir, id+".toml")
	root, err := os.OpenRoot(s.Dir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	f, e := root.OpenFile(id+".toml", os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if errors.Is(e, os.ErrExist) {
		return path, nil
	}
	if e != nil {
		return "", e
	}
	_, e = f.WriteString(engines[engine].template)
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
	if err := toml.Unmarshal([]byte(engines[p.Engine].template), &t.Options); err != nil {
		return t, err
	}
	path := filepath.Join(s.Dir, p.ID+".toml")
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return t, err
	}
	if err = toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&t.Options); err != nil {
		if parse, ok := errors.AsType[*toml.DecodeError](err); ok {
			line, _ := parse.Position()
			return t, fmt.Errorf("%s line %d: %w", path, line, errInvalidTOML)
		}
		return t, fmt.Errorf("%s: %w", path, errInvalidSettings)
	}
	if t.IdleMinutes < 0 || t.IdleMinutes > 1440 {
		return t, errIdleTimeout
	}
	if t.ConnectSeconds < 1 || t.ConnectSeconds > 60 || t.QuerySeconds < 1 || t.QuerySeconds > 3600 {
		return t, errTimeoutRange
	}
	if engines[p.Engine].file {
		return t, nil // The remaining settings are for servers.
	}
	if strings.ContainsRune(t.Postgres.Application, 0) {
		return t, errApplicationName
	}
	for _, part := range t.Postgres.SearchPath {
		if part == "" || strings.ContainsRune(part, 0) {
			return t, errSearchPath
		}
	}
	if t.TLS && t.CAFile != "" {
		if !filepath.IsAbs(t.CAFile) {
			return t, errCAFile
		}
		t.CA, err = os.ReadFile(t.CAFile)
		if err != nil {
			return t, err
		}
	}
	return t, nil
}

// TLSConfig verifies the server, with ca_file if it is set.
func (t Target) TLSConfig() (*tls.Config, error) {
	config := &tls.Config{ServerName: t.Host, MinVersion: tls.VersionTLS12}
	if t.CAFile != "" {
		config.RootCAs = x509.NewCertPool()
		if !config.RootCAs.AppendCertsFromPEM(t.CA) {
			return nil, errInvalidCA
		}
	}
	return config, nil
}

// SearchPath quotes each schema name for the PostgreSQL search_path parameter.
func (t Target) SearchPath() string {
	names := make([]string, len(t.Postgres.SearchPath))
	for i, s := range t.Postgres.SearchPath {
		names[i] = pgx.Identifier{s}.Sanitize()
	}
	return strings.Join(names, ",")
}

// Keep the approved identity inside the vault, separate from editable profiles.
type secret struct {
	Binding  credentialTarget
	Password string
}

type credentialTarget struct {
	ID, Host, Database, Username, Environment string
	Port                                      uint16
	TLS                                       bool
	CAHash                                    [sha256.Size]byte
}

func (t Target) binding() credentialTarget {
	return credentialTarget{
		ID: t.ID, Host: t.Host, Port: t.Port, Database: t.Database,
		Username: t.Username, Environment: t.Environment, TLS: t.TLS, CAHash: sha256.Sum256(t.CA),
	}
}

// Resolve validates the profile and retrieves a password only for an approved target.
func (s Store) Resolve(p Profile, password string) (Target, error) {
	t, err := s.resolve(p)
	if err != nil {
		return t, err
	}
	if strings.ContainsRune(password, 0) {
		return t, errPassword
	}
	if p.Remember && password == "" {
		raw, e := keyring.Get("Rilo", p.ID)
		var saved secret
		if e != nil || json.Unmarshal([]byte(raw), &saved) != nil || saved.Binding != t.binding() {
			return t, errPasswordRequired
		}
		password = saved.Password
	}
	t.Password = password
	return t, nil
}

func forget(id string) error {
	err := keyring.Delete("Rilo", id)
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return errDeletePassword
	}
	return nil
}

// Save updates a profile and its optional vault entry together.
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
		} else if strings.EqualFold(v.name(), p.name()) {
			return errDuplicateAlias
		}
	}

	var change *secret
	if p.Remember && password != "" {
		change = &secret{Binding: t.binding(), Password: t.Password}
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
		return errVaultUnavailable
	}
	if next == nil {
		if err := forget(id); err != nil {
			return err
		}
	} else {
		data, marshalErr := json.Marshal(next)
		if marshalErr != nil {
			return errPassword
		}
		if err := keyring.Set("Rilo", id, string(data)); err != nil {
			return errSavePassword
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

// Move puts a profile at position to of the list.
func (s Store) Move(id string, to int) error {
	list, err := s.List()
	if err != nil {
		return err
	}
	from := slices.IndexFunc(list, func(p Profile) bool { return p.ID == id })
	if from < 0 {
		return errProfileNotFound
	}
	p := list[from]
	list = slices.Delete(list, from, from+1)
	return s.write(slices.Insert(list, min(max(to, 0), len(list)), p))
}

// Delete removes a profile and its stored password, retaining hand-edited TOML.
func (s Store) Delete(id string) error {
	if !validID(id) {
		return errInvalidID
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
	return errProfileNotFound
}
