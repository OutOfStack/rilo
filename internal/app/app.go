// Package app coordinates Wails, connection profiles and database sessions.
package app

import (
	"context"
	"crypto/rand"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/engine/cassandra"
	"github.com/outofstack/rilo/internal/engine/clickhouse"
	"github.com/outofstack/rilo/internal/engine/mongodb"
	"github.com/outofstack/rilo/internal/engine/postgres"
	"github.com/outofstack/rilo/internal/engine/redis"
	"github.com/outofstack/rilo/internal/engine/sqlite"
	"github.com/outofstack/rilo/internal/engine/vertica"
	"github.com/outofstack/rilo/internal/profiles"
)

var (
	errAlreadyConnected  = errors.New("profile already connected")
	errEditActive        = errors.New("disconnect before editing the active profile")
	errDeleteActive      = errors.New("disconnect before deleting the active profile")
	errStaleConnection   = errors.New("connection changed. Reconnect explicitly")
	errSessionLimit      = errors.New("close a query tab before opening another database session (limit 8)")
	errBusy              = errors.New("session busy")
	errSessionLost       = errors.New("session lost. Close the tab or reconnect")
	errMissingRun        = errors.New("missing tab or request")
	errInvalidTab        = errors.New("invalid tab")
	errRunning           = errors.New("cancel the running request first")
	errOpenTransaction   = errors.New("transaction still open")
	errConnectionChanged = errors.New("connection changed")
	errDialCancelled     = errors.New("connection attempt cancelled")
	errActiveRequests    = errors.New("wait for running requests before disconnecting")
	errOpenTransactions  = errors.New("finish open transactions before disconnecting")
	errExportTransaction = errors.New("finish the open transaction before exporting all rows")
	errPageTransaction   = errors.New("finish the open transaction before showing other rows")
	errInvalidObject     = errors.New("invalid object name")
)

// App owns the connected databases and exposes its commands to Wails.
type App struct {
	dialogs      fileDialogs
	store        profiles.Store
	resolve      func(profiles.Profile, string) (profiles.Target, error)
	profilesMu   sync.Mutex
	mu           sync.Mutex
	workspaces   map[string]*workspace
	dialing      map[string]context.CancelFunc
	stopIdle     context.CancelFunc
	draftsDirty  bool
	draftsCall   int64
	chosenFolder string
}

type workspace struct {
	target   profiles.Target
	sessions map[string]*session
	lastUsed time.Time
	metadata sync.Mutex
}

// New creates a disconnected workspace backed by store.
func New(store profiles.Store) *App {
	return &App{
		dialogs: testDialogs, store: store, resolve: store.Resolve,
		workspaces: make(map[string]*workspace),
		dialing:    make(map[string]context.CancelFunc),
	}
}

// driver holds what the app needs from an engine before it has a session.
type driver struct {
	connect func(context.Context, profiles.Target) (engine.Conn, engine.Info, error)
	// quote returns a dotted name with quoted parts.
	quote func(parts ...string) string
	// importNote explains how a CSV import treats values and errors.
	importNote string
	// limits reports that a SELECT can end in LIMIT. The other engines limit rows only in their protocol.
	limits bool
}

const (
	oneTransaction = "Empty fields are empty strings. The entire import is one transaction."
	eachRow        = "The server converts them to the column types. Empty fields are empty strings in text columns and are skipped in others. A row with an existing key replaces its values. There is no transaction, so a failed import can leave some rows."
)

var drivers = map[string]driver{
	"":                 {connector(postgres.Connect), quoteName, oneTransaction, true},
	profiles.SQLite:    {connector(sqlite.Connect), quoteName, oneTransaction, true},
	profiles.Vertica:   {connector(vertica.Connect), quoteName, oneTransaction, true},
	profiles.Cassandra: {connector(cassandra.Connect), quoteName, eachRow, false},
	profiles.ScyllaDB:  {connector(cassandra.Connect), quoteName, eachRow, false},
	// Collections and keys do not accept a CSV import.
	profiles.MongoDB: {connector(mongodb.Connect), quoteName, "", false},
	profiles.Redis:   {connector(redis.Connect), quoteName, "", false},
	profiles.ClickHouse: {
		connector(clickhouse.Connect), clickhouse.Quote,
		"ClickHouse converts them to the column types and reads an empty integer or decimal as 0. Rows are added in batches of up to 100,000 without a transaction, so a failed import can leave earlier batches.",
		true,
	},
}

func quoteName(parts ...string) string { return pgx.Identifier(parts).Sanitize() }

// connector returns no connection after an error. A nil *Conn inside the interface would not equal nil.
func connector[C engine.Conn](connect func(context.Context, profiles.Target) (C, engine.Info, error)) func(context.Context, profiles.Target) (engine.Conn, engine.Info, error) {
	return func(ctx context.Context, t profiles.Target) (engine.Conn, engine.Info, error) {
		c, info, err := connect(ctx, t)
		if err != nil {
			return nil, info, err
		}
		return c, info, nil
	}
}

type session struct {
	conn   engine.Conn
	limits bool
	run    string
	cancel context.CancelFunc
}

func (s *session) open(ctx context.Context, t profiles.Target) (engine.Info, error) {
	d := drivers[t.Engine]
	c, info, err := d.connect(ctx, t)
	s.conn, s.limits = c, d.limits
	return info, err
}

// rejectedLimit matches the syntax errors that a server finds before a query starts.
// An error that a function raises has another code, or no position if it comes from SQL that the function runs.
var rejectedLimit = regexp.MustCompile(`(?is)^(?:42601 · .*\(position \d+\)|62 · syntax error.*|near "limit": syntax error.*)\.?$`)

// query runs statements and adds the limit of sink to the plain ones.
func (s *session) query(ctx context.Context, statements []string, sink *engine.Sink, readOnly bool) engine.Outcome {
	if !s.limits {
		return s.conn.Run(ctx, statements, sink, readOnly)
	}
	limited := make([]string, len(statements))
	for i, text := range statements {
		limited[i] = sink.Limit(text)
	}
	idle := !s.conn.InTransaction()
	out := s.conn.Run(ctx, limited, sink, readOnly)
	// Nothing ran, so this is safe. The user must not see an error about text that Rilo added.
	if idle && len(statements) == 1 && limited[0] != statements[0] && rejectedLimit.MatchString(out.Error) {
		return s.conn.Run(ctx, statements, sink, readOnly)
	}
	return out
}

func (s *session) close(ctx context.Context) {
	if s.conn != nil {
		s.conn.Close(ctx)
	}
}

// Connection identifies a workspace without exposing its credentials.
type Connection struct {
	Token string
	Info  engine.Info
}

// NewProfile returns a fresh profile for the connection editor.
func (a *App) NewProfile() profiles.Profile { return profiles.New() }

// Profiles lists saved connections without resolving any secrets.
func (a *App) Profiles() ([]profiles.Profile, error) {
	a.profilesMu.Lock()
	defer a.profilesMu.Unlock()
	return a.store.List()
}

// SaveProfile persists a new or disconnected profile.
func (a *App) SaveProfile(p profiles.Profile, password string) error {
	a.profilesMu.Lock()
	defer a.profilesMu.Unlock()
	if a.using(p.ID) {
		return errEditActive
	}
	return a.store.Save(p, password)
}

// DeleteProfile removes a disconnected profile and its saved password.
func (a *App) DeleteProfile(id string) error {
	a.profilesMu.Lock()
	defer a.profilesMu.Unlock()
	if a.using(id) {
		return errDeleteActive
	}
	return a.store.Delete(id)
}

// MoveProfile puts a profile at position to of the list. It can be connected.
func (a *App) MoveProfile(id string, to int) error {
	a.profilesMu.Lock()
	defer a.profilesMu.Unlock()
	return a.store.Move(id, to)
}

func (a *App) using(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, w := range a.workspaces {
		if w.target.ID == id {
			return true
		}
	}
	return false
}

// CancelConnection interrupts a pending test or connection, never an established session.
func (a *App) CancelConnection(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if cancel := a.dialing[id]; cancel != nil {
		cancel()
	}
}

// Register before waiting for the profile lock or a password vault prompt.
func (a *App) beginDial(id string) (context.Context, func(), error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.dialing[id] != nil {
		return nil, nil, errBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.dialing[id] = cancel
	return ctx, func() {
		a.mu.Lock()
		delete(a.dialing, id)
		a.mu.Unlock()
		cancel()
	}, nil
}

func (a *App) dial(ctx context.Context, s *session, p profiles.Profile, password string) (profiles.Target, engine.Info, error) {
	t, err := a.resolve(p, password)
	var info engine.Info
	if err == nil && ctx.Err() == nil {
		info, err = s.open(ctx, t)
	}
	// Cancellation can race with a successful handshake. Do not retire the previous session.
	if ctx.Err() != nil {
		s.close(context.WithoutCancel(ctx))
		return profiles.Target{}, engine.Info{}, errDialCancelled
	}
	return t, info, err
}

// Test verifies a target with a temporary connection.
func (a *App) Test(p profiles.Profile, password string) (engine.Info, error) {
	ctx, finish, err := a.beginDial(p.ID)
	if err != nil {
		return engine.Info{}, err
	}
	defer finish()
	s := &session{}
	_, info, err := a.dial(ctx, s, p, password)
	if err == nil {
		s.close(context.Background())
	}
	return info, err
}

// Connect opens an independent workspace, optionally retiring the previous one after success.
func (a *App) Connect(p profiles.Profile, password, disconnectToken string) (Connection, error) {
	ctx, finish, err := a.beginDial(p.ID)
	if err != nil {
		return Connection{}, err
	}
	defer finish()
	a.profilesMu.Lock()
	defer a.profilesMu.Unlock()
	if ctx.Err() != nil {
		return Connection{}, errDialCancelled
	}
	if a.using(p.ID) {
		return Connection{}, errAlreadyConnected
	}
	metadata := &session{}
	t, info, err := a.dial(ctx, metadata, p, password)
	if err != nil {
		return Connection{}, err
	}
	// The server accepted this password, so replace any outdated one in the vault.
	if p.Remember && password != "" {
		if err = a.store.Save(p, password); err != nil {
			metadata.close(context.Background())
			return Connection{}, err
		}
	}
	if ctx.Err() != nil {
		metadata.close(context.Background())
		return Connection{}, errDialCancelled
	}
	if disconnectToken != "" {
		if err = a.Disconnect(disconnectToken); err != nil {
			metadata.close(context.Background())
			return Connection{}, err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	token := rand.Text()
	a.workspaces[token] = &workspace{target: t, sessions: map[string]*session{"": metadata}, lastUsed: time.Now()}
	return Connection{token, info}, nil
}

// The empty key is reserved for catalog work. A busy session is owned by its caller.
// unbounded sets no deadline. The caller bounds its own work or lets the user cancel it.
func (a *App) lease(token, key, run string, unbounded bool) (context.Context, *session, func(), error) {
	a.mu.Lock()
	w := a.workspaces[token]
	if w == nil {
		a.mu.Unlock()
		return nil, nil, nil, errStaleConnection
	}
	s := w.sessions[key]
	if s == nil {
		if len(w.sessions) >= 9 {
			a.mu.Unlock()
			return nil, nil, nil, errSessionLimit
		}
		s = &session{}
		w.sessions[key] = s
	}
	if s.cancel != nil {
		a.mu.Unlock()
		return nil, nil, nil, errBusy
	}
	target := w.target
	ctx := context.Background()
	var cancel context.CancelFunc
	if unbounded {
		ctx, cancel = context.WithCancel(ctx)
	} else {
		ctx, cancel = context.WithTimeout(ctx, target.QueryTimeout())
	}
	s.run, s.cancel = run, cancel
	a.mu.Unlock()
	release := func() {
		cancel()
		a.mu.Lock()
		s.cancel = nil
		s.run = ""
		w.lastUsed = time.Now()
		detached := a.workspaces[token] != w || w.sessions[key] != s
		a.mu.Unlock()
		if detached {
			s.close(ctx)
		}
	}
	// Metadata work keeps no session state, so a lost connection is safe to replace.
	if s.conn == nil || key == "" && s.conn.Closed() {
		if _, err := s.open(ctx, target); err != nil {
			a.mu.Lock()
			if key != "" && w.sessions[key] == s {
				delete(w.sessions, key)
			}
			a.mu.Unlock()
			release()
			return nil, nil, nil, err
		}
	}
	if s.conn.Closed() {
		release()
		return nil, nil, nil, errSessionLost
	}
	return ctx, s, release, nil
}

// leaseMetadata leases the catalog session. Unlike runs in a tab, its calls wait for each other.
func (a *App) leaseMetadata(token string, unbounded bool) (context.Context, *session, func(), error) {
	a.mu.Lock()
	w := a.workspaces[token]
	a.mu.Unlock()
	if w == nil {
		return nil, nil, nil, errStaleConnection
	}
	w.metadata.Lock()
	ctx, s, release, err := a.lease(token, "", "", unbounded)
	if err != nil {
		w.metadata.Unlock()
		return nil, nil, nil, err
	}
	return ctx, s, func() {
		release()
		w.metadata.Unlock()
	}, nil
}

// The grid renders every row it gets.
// ponytail: more rows need a virtualized grid.
const maxRows = 10_000

// Run executes the supplied statements on the tab’s dedicated session and keeps up to limit rows of each result.
func (a *App) Run(token, tab, run string, statements []string, limit int) (engine.Outcome, error) {
	return a.show(token, tab, run, statements, 0, limit, false)
}

// maxSkip keeps the number of wanted rows within what every driver accepts.
const maxSkip = 1_000_000_000

// Page runs a query again in its tab and keeps up to limit rows after the first skip rows. It never writes.
func (a *App) Page(token, tab, run, query string, skip, limit int) (engine.Outcome, error) {
	return a.show(token, tab, run, []string{query}, skip, limit, true)
}

// show runs statements in a tab and bounds the rows that it keeps. If again is set, they ran before and must only read.
func (a *App) show(token, tab, run string, statements []string, skip, limit int, again bool) (engine.Outcome, error) {
	if tab == "" || run == "" {
		return engine.Outcome{}, errMissingRun
	}
	ctx, s, release, err := a.lease(token, tab, run, false)
	if err != nil {
		return engine.Outcome{}, err
	}
	defer release()
	if again && s.conn.InTransaction() {
		return engine.Outcome{}, errPageTransaction
	}
	sink := engine.NewPage(max(0, min(skip, maxSkip)), max(1, min(limit, maxRows)))
	return s.query(ctx, statements, sink, again), nil
}

// Cancel interrupts only the matching run, even if the tab has since been reused.
func (a *App) Cancel(token, tab, run string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.workspaces[token]
	if w == nil {
		return
	}
	if s := w.sessions[tab]; run != "" && s != nil && s.run == run && s.cancel != nil {
		s.cancel()
	}
}

// CloseTab releases a session and requires explicit approval to discard a transaction.
func (a *App) CloseTab(token, tab string, discard bool) error {
	a.mu.Lock()
	w := a.workspaces[token]
	if tab == "" || w == nil {
		a.mu.Unlock()
		return errInvalidTab
	}
	s := w.sessions[tab]
	if s == nil {
		a.mu.Unlock()
		return nil
	}
	if s.cancel != nil {
		a.mu.Unlock()
		return errRunning
	}
	if inTransaction(s) && !discard {
		a.mu.Unlock()
		return errOpenTransaction
	}
	delete(w.sessions, tab)
	a.mu.Unlock()
	s.close(context.Background())
	return nil
}

func inTransaction(s *session) bool {
	return s.conn != nil && s.conn.InTransaction()
}

func (w *workspace) busy() error {
	for _, s := range w.sessions {
		if s.cancel != nil {
			return errActiveRequests
		}
		if inTransaction(s) {
			return errOpenTransactions
		}
	}
	return nil
}

func (w *workspace) close(ctx context.Context) {
	for _, s := range w.sessions {
		if s.cancel != nil {
			s.cancel()
		} else {
			s.close(ctx)
		}
	}
}

// Disconnect closes one profile without interrupting queries or open transactions.
func (a *App) Disconnect(token string) error {
	a.mu.Lock()
	w := a.workspaces[token]
	if w == nil {
		a.mu.Unlock()
		return errConnectionChanged
	}
	if err := w.busy(); err != nil {
		a.mu.Unlock()
		return err
	}
	delete(a.workspaces, token)
	a.mu.Unlock()
	w.close(context.Background())
	return nil
}

// Catalog lists visible schemas and relations in the active database.
func (a *App) Catalog(token string) ([]engine.Relation, error) {
	ctx, s, done, err := a.leaseMetadata(token, false)
	if err != nil {
		return nil, err
	}
	defer done()
	return s.conn.Catalog(ctx)
}

// Details reads columns, constraints, indexes and SQL drafts for a relation.
func (a *App) Details(token string, obj engine.Relation) (engine.Details, error) {
	if obj.Name == "" || strings.ContainsRune(obj.Name+obj.Schema, 0) {
		return engine.Details{}, errInvalidObject
	}
	ctx, s, done, err := a.leaseMetadata(token, false)
	if err != nil {
		return engine.Details{}, err
	}
	defer done()
	return s.conn.Details(ctx, obj)
}

// Activity lists client sessions visible to the connected role.
func (a *App) Activity(token string) (engine.Outcome, error) {
	ctx, s, done, err := a.leaseMetadata(token, false)
	if err != nil {
		return engine.Outcome{}, err
	}
	defer done()
	return s.conn.Activity(ctx), nil
}

// DatabaseInfo describes the database and its server, such as users, roles and extensions.
func (a *App) DatabaseInfo(token string) ([]engine.Section, error) {
	ctx, s, done, err := a.leaseMetadata(token, false)
	if err != nil {
		return nil, err
	}
	defer done()
	return s.conn.Overview(ctx), nil
}
