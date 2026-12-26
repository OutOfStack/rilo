// Package app coordinates Wails, connection profiles and PostgreSQL sessions.
package app

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/outofstack/rilo/internal/engine/postgres"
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
	errActiveRequests    = errors.New("wait for running requests before disconnecting")
	errOpenTransactions  = errors.New("finish open transactions before disconnecting")
	errInvalidObject     = errors.New("invalid object name")
)

// App owns the connected databases and exposes its commands to Wails.
type App struct {
	dialogs      fileDialogs
	store        profiles.Store
	profilesMu   sync.Mutex
	mu           sync.Mutex
	workspaces   map[string]*workspace
	stopIdle     context.CancelFunc
	draftsDirty  bool
	draftsCall   int64
	chosenFolder string
}

type workspace struct {
	target   profiles.Target
	sessions map[string]*session
	lastUsed time.Time
}

// New creates a disconnected workspace backed by store.
func New(store profiles.Store) *App {
	return &App{dialogs: testDialogs, store: store, workspaces: make(map[string]*workspace)}
}

type session struct {
	guard  bool
	conn   *pgx.Conn
	run    string
	cancel context.CancelFunc
}

// Connection identifies a workspace without exposing its credentials.
type Connection struct {
	Token string
	Info  postgres.Info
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

// Test verifies a target with a temporary connection.
func (a *App) Test(p profiles.Profile, password string) (postgres.Info, error) {
	t, err := a.store.Resolve(p, password)
	if err != nil {
		return postgres.Info{}, err
	}
	ctx := context.Background()
	c, info, err := postgres.Connect(ctx, t)
	postgres.Close(ctx, c)
	return info, err
}

// Connect opens an independent workspace, optionally retiring the previous one after success.
func (a *App) Connect(p profiles.Profile, password, disconnectToken string) (Connection, error) {
	a.profilesMu.Lock()
	defer a.profilesMu.Unlock()
	if a.using(p.ID) {
		return Connection{}, errAlreadyConnected
	}
	t, err := a.store.Resolve(p, password)
	if err != nil {
		return Connection{}, err
	}
	ctx := context.Background()
	c, info, err := postgres.Connect(ctx, t)
	if err != nil {
		return Connection{}, err
	}
	// The server accepted this password, so replace any outdated one in the vault.
	if p.Remember && password != "" {
		if err = a.store.Save(p, password); err != nil {
			postgres.Close(ctx, c)
			return Connection{}, err
		}
	}
	if disconnectToken != "" {
		if err = a.Disconnect(disconnectToken); err != nil {
			postgres.Close(ctx, c)
			return Connection{}, err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	token := rand.Text()
	a.workspaces[token] = &workspace{target: t, sessions: map[string]*session{"": {conn: c, guard: t.Guard}}, lastUsed: time.Now()}
	return Connection{token, info}, nil
}

// The empty key is reserved for catalog work. A busy session is owned by its caller.
// perStatement leaves deadlines to callers that run many statements.
func (a *App) lease(token, key, run string, perStatement bool) (context.Context, *session, func(), error) {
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
		s = &session{guard: w.target.Guard}
		w.sessions[key] = s
	}
	if s.cancel != nil {
		a.mu.Unlock()
		return nil, nil, nil, errBusy
	}
	target := w.target
	ctx := context.Background()
	var cancel context.CancelFunc
	if perStatement {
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
			postgres.Close(ctx, s.conn)
		}
	}
	// Metadata work keeps no session state, so a lost connection is safe to replace.
	if s.conn == nil || key == "" && s.conn.IsClosed() {
		c, _, err := postgres.Connect(ctx, target)
		if err != nil {
			a.mu.Lock()
			if key != "" && w.sessions[key] == s {
				delete(w.sessions, key)
			}
			a.mu.Unlock()
			release()
			return nil, nil, nil, err
		}
		s.conn = c
	}
	if s.conn.IsClosed() {
		release()
		return nil, nil, nil, errSessionLost
	}
	return ctx, s, release, nil
}

// Run executes the supplied SQL on the tab’s dedicated session.
func (a *App) Run(token, tab, run, sql string) (postgres.Outcome, error) {
	if tab == "" || run == "" {
		return postgres.Outcome{}, errMissingRun
	}
	ctx, s, release, err := a.lease(token, tab, run, false)
	if err != nil {
		return postgres.Outcome{}, err
	}
	defer release()
	return postgres.Run(ctx, s.conn, sql, s.guard), nil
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
	postgres.Close(context.Background(), s.conn)
	return nil
}

func inTransaction(s *session) bool {
	return s.conn != nil && !s.conn.IsClosed() && s.conn.PgConn().TxStatus() != 'I'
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
			postgres.Close(ctx, s.conn)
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
func (a *App) Catalog(token string) ([]postgres.Relation, error) {
	ctx, s, done, err := a.lease(token, "", "", false)
	if err != nil {
		return nil, err
	}
	defer done()
	return postgres.Catalog(ctx, s.conn)
}

// Details reads columns, constraints, indexes and SQL drafts for a relation.
func (a *App) Details(token string, obj postgres.Relation) (postgres.Details, error) {
	if obj.Name == "" || strings.ContainsRune(obj.Name+obj.Schema, 0) {
		return postgres.Details{}, errInvalidObject
	}
	ctx, s, done, err := a.lease(token, "", "", false)
	if err != nil {
		return postgres.Details{}, err
	}
	defer done()
	return postgres.DetailsFor(ctx, s.conn, obj)
}

// Activity lists client sessions visible to the connected role.
func (a *App) Activity(token string) (postgres.Outcome, error) {
	ctx, s, done, err := a.lease(token, "", "", false)
	if err != nil {
		return postgres.Outcome{}, err
	}
	defer done()
	return postgres.Run(ctx, s.conn, postgres.ActivitySQL, true), nil
}
