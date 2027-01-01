// Package redis runs commands and reads metadata of Redis servers for the desktop client.
package redis

import (
	"bufio"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"iter"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/profiles"
)

var (
	errCertificate     = errors.New("TLS certificate verification failed. Check host and advanced ca_file")
	errHostLookup      = errors.New("host lookup failed")
	errConnectTimeout  = errors.New("connection timed out. Check host, port and Use TLS")
	errConnection      = errors.New("connection failed. Check host, port and Use TLS")
	errAuthentication  = errors.New("authentication failed")
	errLoginRequired   = errors.New("the server requires a password")
	errDatabaseMissing = errors.New("the server has no database with this number")
	errOldServer       = errors.New("the server is older than Redis 6")
	errServerRejected  = errors.New("the server rejected connection")
	errUnusable        = errors.New("this command does not work in Rilo, because it changes how the connection works")
	errSelectInMulti   = errors.New("run SELECT outside MULTI")
	errWatchLost       = errors.New("the connection was lost, and WATCH with it. This command was not sent. Start again with WATCH")
	errImport          = errors.New("CSV import is not available for Redis")
)

const (
	commandHello    = "HELLO 3 SETNAME Rilo"
	commandLogin    = "HELLO 3 AUTH ? ? SETNAME Rilo"
	commandSelect   = "SELECT ?"
	commandPing     = "PING"
	commandClients  = "CLIENT LIST"
	commandInfo     = "INFO"
	commandUsers    = "ACL USERS"
	commandUser     = "ACL GETUSER ?"
	commandModules  = "MODULE LIST"
	commandKeys     = "SCAN ? MATCH ? COUNT 1000"
	commandType     = "TYPE ?"
	commandExpiry   = "PTTL ?"
	commandEncoding = "OBJECT ENCODING ?"
	commandMemory   = "MEMORY USAGE ?"
	commandFields   = "HRANDFIELD ? 50"
)

// execute runs the commands that wait since MULTI.
const execute = "EXEC"

// States of MULTI, as engine.Outcome reports them.
const (
	idle   = "I"
	open   = "T"
	failed = "E" // The server refused a command, so EXEC will fail.
)

// serverError is an error reply. The connection stays usable.
type serverError string

func (e serverError) Error() string { return string(e) }

// code returns the first word, such as WRONGPASS or ERR.
func (e serverError) code() string {
	code, _, _ := strings.Cut(string(e), " ")
	return code
}

// Conn runs one command at a time on one connection. It replaces a lost one before the next command.
type Conn struct {
	target    profiles.Target
	wire      *wire // Nil after the connection was lost.
	used      time.Time
	database  string // Changed by SELECT.
	tx        string
	watching  bool
	unwatched bool // WATCH was lost with a connection. The next command must not go on without it.
	closed    bool
}

// Connect verifies the server, the user and the database number.
func Connect(ctx context.Context, t profiles.Target) (*Conn, engine.Info, error) {
	start := time.Now()
	c := &Conn{target: t, database: strings.TrimPrefix(t.Database, "db"), tx: idle}
	hello, err := c.dial(ctx)
	if err != nil {
		return nil, engine.Info{}, err
	}
	return c, engine.Info{
		Version: hello.fields()["version"].text, User: t.Username, Database: t.Database, Schema: "db" + c.database,
		Latency: time.Since(start).Milliseconds(),
	}, nil
}

// dial opens the connection and returns what the server tells about itself.
func (c *Conn) dial(ctx context.Context) (hello reply, err error) {
	ctx, cancel := context.WithTimeout(ctx, c.target.ConnectTimeout())
	defer cancel()
	address := net.JoinHostPort(c.target.Host, strconv.Itoa(int(c.target.Port)))
	var conn net.Conn
	if c.target.TLS {
		config, e := c.target.TLSConfig()
		if e != nil {
			return hello, e
		}
		conn, err = (&tls.Dialer{Config: config}).DialContext(ctx, "tcp", address)
	} else {
		conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", address)
	}
	if err != nil {
		return hello, connectError(ctx, err)
	}
	c.wire = &wire{Conn: conn, in: bufio.NewReaderSize(conn, 64<<10)}
	commands := [][]string{command(commandHello)}
	if c.target.Username != "" || c.target.Password != "" {
		commands[0] = command(commandLogin, cmp.Or(c.target.Username, "default"), c.target.Password)
	}
	// Servers that have only one database may not know SELECT.
	if c.database != "0" {
		commands = append(commands, command(commandSelect, c.database))
	}
	replies, err := c.exchange(ctx, commands...)
	switch {
	// A server that refuses the connection can close it right after saying why.
	case replies[0].kind == kindError:
		err = serverError(replies[0].text)
	case err == nil && len(replies) > 1 && replies[1].kind == kindError:
		e := serverError(replies[1].text)
		if err = e; e.code() == "ERR" {
			err = errDatabaseMissing
		}
	}
	if err != nil {
		c.drop()
		return hello, connectError(ctx, err)
	}
	return replies[0], nil
}

func connectError(ctx context.Context, err error) error {
	var cert *tls.CertificateVerificationError
	var dns *net.DNSError
	if e, ok := errors.AsType[serverError](err); ok {
		switch {
		case e.code() == "WRONGPASS":
			return errAuthentication
		case e.code() == "NOAUTH":
			return errLoginRequired
		case e.code() == "NOPROTO" || strings.Contains(string(e), "unknown command"):
			return errOldServer
		}
		return fmt.Errorf("%w (%s)", errServerRejected, e.code())
	}
	switch {
	case errors.Is(err, errDatabaseMissing):
		return err
	case errors.As(err, &cert):
		return errCertificate
	case errors.As(err, &dns):
		return errHostLookup
	case ctx.Err() != nil:
		return errConnectTimeout
	default:
		return errConnection
	}
}

// guarded calls talk and ends its blocked reads and writes with ctx. Afterwards the connection may hold half a reply.
func (c *Conn) guarded(ctx context.Context, talk func(*wire) error) error {
	w := c.wire
	stop := context.AfterFunc(ctx, func() { _ = w.SetDeadline(time.Unix(1, 0)) })
	err := talk(w)
	if !stop() {
		c.drop()
		return ctx.Err()
	}
	if _, ok := errors.AsType[serverError](err); err != nil && !ok {
		c.drop()
	}
	c.used = time.Now()
	return err
}

// drop closes the connection. The server forgets MULTI and WATCH with it.
func (c *Conn) drop() {
	if c.wire != nil {
		_ = c.wire.Close()
	}
	c.unwatched = c.unwatched || c.watching
	c.wire, c.tx, c.watching = nil, idle, false
}

// ready makes sure that there is a connection. A server can close an idle one at any time.
func (c *Conn) ready(ctx context.Context) error {
	// guarded only interrupts. It could still send a command after a cancel.
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// In MULTI, the server would add PING to the commands of the user.
	if c.wire != nil && c.tx == idle && time.Since(c.used) > 10*time.Second {
		// A dead connection may never answer. Do not spend the time of the command on it.
		limited, cancel := context.WithTimeout(ctx, c.target.ConnectTimeout())
		_, err := c.exchange(limited, command(commandPing))
		cancel()
		if ctx.Err() != nil {
			return err
		}
	}
	if c.unwatched {
		c.unwatched = false
		return errWatchLost
	}
	if c.wire != nil {
		return nil
	}
	_, err := c.dial(ctx)
	return err
}

// exchange sends commands on the open connection and returns their replies, which can be errors.
func (c *Conn) exchange(ctx context.Context, commands ...[]string) ([]reply, error) {
	replies := make([]reply, len(commands))
	err := c.guarded(ctx, func(w *wire) error {
		e := w.send(commands...)
		for i := 0; i < len(commands) && e == nil; i++ {
			replies[i], e = w.answer()
		}
		return e
	})
	return replies, err
}

// ask runs one of Rilo's own commands.
func (c *Conn) ask(ctx context.Context, args []string) (reply, error) {
	if err := c.ready(ctx); err != nil {
		return reply{}, err
	}
	replies, err := c.exchange(ctx, args)
	if err == nil && replies[0].kind == kindError {
		err = serverError(replies[0].text)
	}
	return replies[0], err
}

// Close ends the connection.
func (c *Conn) Close(context.Context) {
	c.drop()
	c.closed = true
}

// Closed reports whether Close was called. A lost connection is replaced by the next command.
func (c *Conn) Closed() bool { return c.closed }

// InTransaction reports whether commands wait for EXEC.
func (c *Conn) InTransaction() bool { return c.tx != idle }

// Append is not available, because a key is not a table.
func (c *Conn) Append(context.Context, string, []string, iter.Seq2[[]string, error]) (int, error) {
	return 0, errImport
}

// Run executes the commands in order and stops at the first error.
func (c *Conn) Run(ctx context.Context, statements []string, sink *engine.Sink, readOnly bool) (out engine.Outcome) {
	start := time.Now()
	defer func() {
		out.Elapsed = time.Since(start).Milliseconds()
		out.Tx = c.tx
	}()
	if len(statements) == 0 {
		out.Error = "Select a command to run."
		return out
	}
	for i, statement := range statements {
		where, earlier := "", ""
		if len(statements) > 1 {
			where = fmt.Sprintf("Command %d: ", i+1)
		}
		if i > 0 {
			earlier = " Earlier commands ran."
		}
		args, err := parse(statement)
		if err != nil {
			out.Error = where + engine.Sentence(err.Error()) + earlier
			return out
		}
		// The buttons of the app send these.
		switch strings.ToUpper(statement) {
		case "COMMIT":
			args[0] = execute
		case "ROLLBACK":
			args[0] = "DISCARD"
		}
		write := !in(reads, args)
		if write && (c.target.Guard || readOnly) {
			out.Error = where + "Read-only mode blocks writes. Only commands that read, such as GET and SCAN, can run." + earlier
			return out
		}
		exec := strings.EqualFold(args[0], execute)
		// In MULTI, the server does nothing before EXEC.
		queued := c.InTransaction() && !exec
		result, err := c.run(ctx, args, sink)
		if err != nil {
			out.Error = where + c.describe(ctx, err, exec || !queued && write)
			if queued && c.wire == nil {
				out.Error += " The open MULTI is gone, and nothing in it ran."
			}
			out.Error += earlier
			return out
		}
		out.Add(result)
	}
	return out
}

func (c *Conn) run(ctx context.Context, args []string, sink *engine.Sink) (engine.Result, error) {
	name := strings.ToUpper(args[0])
	result := engine.Result{Columns: []engine.Column{}, Rows: [][]*string{}, Tag: name}
	if in(unusable, args) {
		return result, notSentError{errUnusable}
	}
	if name == "SELECT" && c.InTransaction() {
		return result, errSelectInMulti
	}
	// After an error here nothing was sent.
	if err := c.ready(ctx); err != nil {
		return result, notSentError{err}
	}
	err := c.guarded(ctx, func(w *wire) error {
		if e := w.send(args); e != nil {
			return e
		}
		return w.read(name, &result, sink)
	})
	if c.wire != nil {
		c.follow(name, args, err)
	}
	return result, err
}

// follow keeps track of the state that the server holds for the connection.
func (c *Conn) follow(name string, args []string, err error) {
	switch {
	case name == execute || name == "DISCARD" && err == nil:
		c.tx, c.watching = idle, false
	case err != nil:
		// Refusing these two inside MULTI keeps the commands that wait. Other errors, such as a missing argument, do not.
		harmless := (name == "MULTI" || name == "WATCH") && strings.Contains(err.Error(), "MULTI")
		if c.InTransaction() && !harmless {
			c.tx = failed
		}
	case name == "MULTI":
		c.tx = open
	case c.InTransaction(): // The command only waits for EXEC.
	case name == "WATCH":
		c.watching = true
	case name == "UNWATCH":
		c.watching = false
	case name == "SELECT":
		c.database = args[1]
	}
}

// read turns a reply into rows. It keeps only what the sink takes, so that a long reply does not fill the memory.
func (w *wire) read(name string, result *engine.Result, sink *engine.Sink) error {
	r, count, err := w.top()
	if err != nil {
		return err
	}
	if r.kind == kindNull && name == execute {
		return errNothingRan
	}
	columns := func(values ...reply) {
		names := []string{"value"}
		if len(values) == 2 {
			names = []string{"item", "value"}
			if r.kind == kindMap || name == "HRANDFIELD" {
				names[0] = "field"
			}
		}
		for i, v := range values {
			result.Columns = append(result.Columns, engine.Column{Name: names[i], Type: v.typeName()})
		}
	}
	switch r.kind {
	case kindError:
		return serverError(r.text)
	case kindStatus:
		result.Tag = printable(r.text)
		return nil
	case kindLines:
		columns(r)
		for line := range strings.Lines(r.text) {
			line = printable(strings.TrimRight(line, "\r\n"))
			if !sink.Keep(result, []*string{&line}) {
				break
			}
		}
		return nil
	case kindArray, kindMap:
	default:
		columns(r)
		sink.Keep(result, []*string{r.cell()})
		return nil
	}
	step := 1
	if r.kind == kindMap {
		step = 2
	}
	if count == 0 {
		columns([]reply{{kind: kindNull}, {kind: kindNull}}[:step]...)
	}
	pairs := false
	for i := 0; i < count; i += step {
		values := make([]reply, step)
		for n := range values {
			if values[n], err = w.value(!result.Truncated, 1); err != nil {
				return err
			}
		}
		if result.Truncated {
			continue
		}
		if i == 0 {
			// Such as the members and scores of a sorted set. The replies in EXEC have nothing in common.
			pairs = step == 1 && name != execute && isPair(values[0])
			if pairs {
				columns(values[0].items...)
			} else {
				columns(values...)
			}
		}
		if pairs {
			if isPair(values[0]) {
				values = values[0].items
			} else {
				values = []reply{values[0], {kind: kindNull}}
			}
		}
		row := make([]*string, len(values))
		for n, v := range values {
			row[n] = v.cell()
		}
		sink.Keep(result, row)
	}
	result.Tag += fmt.Sprintf(" %d", len(result.Rows))
	return nil
}

func isPair(r reply) bool { return r.kind == kindArray && len(r.items) == 2 }

// errNothingRan is a serverError, because the connection stays usable.
const errNothingRan = serverError("a watched key changed, so EXEC ran nothing")

// notSentError is an error from before the command reached the server.
type notSentError struct{ error }

// describe returns the message of a failed command.
func (c *Conn) describe(ctx context.Context, err error, writes bool) string {
	_, unsent := errors.AsType[notSentError](err)
	message := ""
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		message = "Statement cancelled after timeout."
	case ctx.Err() != nil:
		message = "Statement cancelled."
	}
	if e, ok := errors.AsType[serverError](err); ok {
		message = engine.Sentence(printable(string(e)))
		if e.code() == "MOVED" || e.code() == "ASK" {
			message += " Another node of the cluster has this key. Connect to that node."
		}
		return message
	}
	if message == "" && (c.wire != nil || unsent || errors.Is(err, errProtocol) || errors.Is(err, errDepth)) {
		return engine.Sentence(err.Error())
	}
	if message == "" {
		message = "Connection lost. The next run connects again."
	}
	if writes && !unsent {
		message += " The server may still apply the command."
	}
	return message
}
