package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/outofstack/rilo/internal/engine/postgres"
	"github.com/outofstack/rilo/internal/profiles"
)

type App struct {
	ctx        context.Context
	store      profiles.Store
	profilesMu sync.Mutex
	mu         sync.Mutex
	token      string
	target     profiles.Target
	sessions   map[string]*session
}

func New(store profiles.Store) *App {
	return &App{store: store}
}

type session struct {
	guard  bool
	conn   *pgx.Conn
	run    string
	cancel context.CancelFunc
}

type Connection struct {
	Token string
	Info  postgres.Info
}

func (a *App) NewProfile() profiles.Profile { return profiles.New() }
func (a *App) Profiles() ([]profiles.Profile, error) {
	a.profilesMu.Lock()
	defer a.profilesMu.Unlock()
	return a.store.List()
}
func (a *App) SaveProfile(p profiles.Profile, password string) error {
	a.profilesMu.Lock()
	defer a.profilesMu.Unlock()
	if a.using(p.ID) {
		return errors.New("disconnect before editing the active profile")
	}
	return a.store.Save(p, password)
}
func (a *App) DeleteProfile(id string) error {
	a.profilesMu.Lock()
	defer a.profilesMu.Unlock()
	if a.using(id) {
		return errors.New("disconnect before deleting the active profile")
	}
	return a.store.Delete(id)
}
func (a *App) using(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.token != "" && a.target.ID == id
}
func (a *App) Test(p profiles.Profile, password string) (postgres.Info, error) {
	t, err := a.store.Resolve(p, password)
	if err != nil {
		return postgres.Info{}, err
	}
	c, info, err := postgres.Connect(a.ctx, t)
	postgres.Close(c)
	return info, err
}

func (a *App) Connect(p profiles.Profile, password string) (Connection, error) {
	a.profilesMu.Lock()
	defer a.profilesMu.Unlock()
	t, err := a.store.Resolve(p, password)
	if err != nil {
		return Connection{}, err
	}
	c, info, err := postgres.Connect(a.ctx, t)
	if err != nil {
		return Connection{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token != "" {
		postgres.Close(c)
		return Connection{}, errors.New("disconnect the current workspace first")
	}
	a.token = rand.Text()
	a.target = t
	a.sessions = map[string]*session{"": {conn: c, guard: t.Guard}}
	return Connection{a.token, info}, nil
}

// The empty key is reserved for catalog work. A busy session is owned by its caller.
// perStatement leaves deadlines to callers that run many statements.
func (a *App) lease(token, key, run string, perStatement bool) (context.Context, *session, func(), error) {
	a.mu.Lock()
	if token == "" || token != a.token {
		a.mu.Unlock()
		return nil, nil, nil, errors.New("connection changed. Reconnect explicitly")
	}
	s := a.sessions[key]
	if s == nil {
		if len(a.sessions) >= 9 {
			a.mu.Unlock()
			return nil, nil, nil, errors.New("close a query tab before opening another database session (limit 8)")
		}
		s = &session{guard: a.target.Guard}
		a.sessions[key] = s
	}
	if s.cancel != nil {
		a.mu.Unlock()
		return nil, nil, nil, errors.New("session busy")
	}
	target := a.target
	var ctx context.Context
	var cancel context.CancelFunc
	if perStatement {
		ctx, cancel = context.WithCancel(a.ctx)
	} else {
		ctx, cancel = context.WithTimeout(a.ctx, target.QueryTimeout())
	}
	s.run, s.cancel = run, cancel
	a.mu.Unlock()
	release := func() {
		cancel()
		a.mu.Lock()
		s.cancel = nil
		s.run = ""
		detached := a.sessions[key] != s
		a.mu.Unlock()
		if detached {
			postgres.Close(s.conn)
		}
	}
	// Metadata work keeps no session state, so a lost connection is safe to replace.
	if s.conn == nil || key == "" && s.conn.IsClosed() {
		c, _, err := postgres.Connect(ctx, target)
		if err != nil {
			a.mu.Lock()
			if key != "" && a.sessions[key] == s {
				delete(a.sessions, key)
			}
			a.mu.Unlock()
			release()
			return nil, nil, nil, err
		}
		s.conn = c
	}
	if s.conn.IsClosed() {
		release()
		return nil, nil, nil, errors.New("session lost. Close the tab or reconnect")
	}
	return ctx, s, release, nil
}

func (a *App) Run(token, tab, run, sql string) (postgres.Outcome, error) {
	if tab == "" || run == "" {
		return postgres.Outcome{}, errors.New("missing tab or request")
	}
	ctx, s, release, err := a.lease(token, tab, run, false)
	if err != nil {
		return postgres.Outcome{}, err
	}
	defer release()
	return postgres.Run(ctx, s.conn, sql, s.guard), nil
}

func (a *App) Cancel(token, tab, run string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.sessions[tab]; token == a.token && run != "" && s != nil && s.run == run && s.cancel != nil {
		s.cancel()
	}
}

func (a *App) CloseTab(token, tab string, discard bool) error {
	a.mu.Lock()
	if tab == "" || token != a.token {
		a.mu.Unlock()
		return errors.New("invalid tab")
	}
	s := a.sessions[tab]
	if s == nil {
		a.mu.Unlock()
		return nil
	}
	if s.cancel != nil {
		a.mu.Unlock()
		return errors.New("cancel the running request first")
	}
	if inTransaction(s) && !discard {
		a.mu.Unlock()
		return errors.New("transaction still open")
	}
	delete(a.sessions, tab)
	a.mu.Unlock()
	postgres.Close(s.conn)
	return nil
}

func inTransaction(s *session) bool {
	return s.conn != nil && !s.conn.IsClosed() && s.conn.PgConn().TxStatus() != 'I'
}

func (a *App) Disconnect(token string, discard bool) error {
	a.mu.Lock()
	if token != a.token {
		a.mu.Unlock()
		return errors.New("connection changed")
	}
	for _, s := range a.sessions {
		if s.cancel != nil {
			a.mu.Unlock()
			return errors.New("wait for running requests before disconnecting")
		}
		if !discard && inTransaction(s) {
			a.mu.Unlock()
			return errors.New("finish open transactions before disconnecting")
		}
	}
	sessions := a.sessions
	a.sessions = nil
	a.token = ""
	a.target = profiles.Target{}
	a.mu.Unlock()
	for _, s := range sessions {
		postgres.Close(s.conn)
	}
	return nil
}

func (a *App) Catalog(token string) ([]postgres.Relation, error) {
	ctx, s, done, err := a.lease(token, "", "", false)
	if err != nil {
		return nil, err
	}
	defer done()
	return postgres.Catalog(ctx, s.conn)
}

func (a *App) Details(token string, obj postgres.Relation) (postgres.Details, error) {
	if obj.Name == "" || strings.ContainsRune(obj.Name+obj.Schema, 0) {
		return postgres.Details{}, fmt.Errorf("invalid object name")
	}
	ctx, s, done, err := a.lease(token, "", "", false)
	if err != nil {
		return postgres.Details{}, err
	}
	defer done()
	return postgres.DetailsFor(ctx, s.conn, obj)
}

func (a *App) Activity(token string) (postgres.Outcome, error) {
	ctx, s, done, err := a.lease(token, "", "", false)
	if err != nil {
		return postgres.Outcome{}, err
	}
	defer done()
	return postgres.Run(ctx, s.conn, postgres.ActivitySQL, true), nil
}
