// Package mongodb runs commands and reads metadata of MongoDB servers for the desktop client.
package mongodb

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"iter"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/profiles"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// MongoDB error codes that change the message shown to the user.
const (
	codeUnauthorized   = 13
	codeAuthentication = 18
	codeAtlas          = 8000
)

var (
	errCertificate    = errors.New("TLS certificate verification failed. Check host and advanced ca_file")
	errHostLookup     = errors.New("host lookup failed. For MongoDB Atlas, set srv = true in the advanced file")
	errSRVLookup      = errors.New("host lookup failed. With srv = true, the host needs SRV records")
	errConnectTimeout = errors.New("connection timed out. Check host, port, Use TLS and any replica_set")
	errConnection     = errors.New("connection failed. Check host, port and Use TLS")
	errAuthentication = errors.New("authentication failed. Check credentials and auth_source in the advanced file")
	errLoginRequired  = errors.New("the server requires a username and password")
	errServerRejected = errors.New("MongoDB rejected connection")
	errStillRunning   = errors.New("the server may still run the command")
	errBulkWrite      = errors.New("some writes failed. Add errorsOnly: true to list them")
	errImport         = errors.New("CSV import is not available for MongoDB")
)

const (
	commandVersion = `{ buildInfo: 1 }`
	// Every user may run this, but only after logging in.
	commandCollections = `{ listCollections: 1, nameOnly: true, authorizedCollections: true }`
	commandKill        = `{ killOp: 1 }`
	commandOwn         = `{ aggregate: 1, cursor: {}, pipeline: [{ $currentOp: {} }] }`
	// This needs the privilege inprog. Free Atlas clusters refuse it to everyone.
	commandRunning = `{ aggregate: 1, cursor: {}, pipeline: [
 { $currentOp: { allUsers: true } },
 { $match: { active: true, connectionId: { $exists: true }, "command.hello": { $exists: false },
   "command.isMaster": { $exists: false }, "command.ismaster": { $exists: false }, "command.pipeline.0.$currentOp": { $exists: false } } },
 { $sort: { microsecs_running: -1 } },
 { $project: { _id: 0, user: { $arrayElemAt: ["$effectiveUsers.user", 0] }, client: 1, app: "$appName",
   seconds: "$secs_running", operation: "$op", namespace: "$ns", command: 1 } },
] }`
	commandOwnRunning = `{ aggregate: 1, cursor: {}, pipeline: [
 { $currentOp: {} },
 { $match: { active: true, "command.hello": { $exists: false }, "command.isMaster": { $exists: false },
   "command.ismaster": { $exists: false }, "command.pipeline.0.$currentOp": { $exists: false } } },
 { $project: { _id: 0, client: 1, app: "$appName", seconds: "$secs_running", operation: "$op", namespace: "$ns", command: 1 } },
] }`
)

// admin is the database of commands about the whole server.
const admin = "admin"

const (
	find      = "find"
	aggregate = "aggregate"
)

// Conn runs one command at a time. It keeps no state between commands.
type Conn struct {
	client   *mongo.Client
	database string
	guard    bool
	closed   bool
}

// Connect verifies the server and the user. MongoDB creates a database with its first collection, so a missing one is no error.
func Connect(ctx context.Context, t profiles.Target) (*Conn, engine.Info, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, t.ConnectTimeout())
	defer cancel()
	o, err := clientOptions(ctx, t)
	if err != nil {
		return nil, engine.Info{}, err
	}
	client, err := mongo.Connect(o)
	if err != nil {
		return nil, engine.Info{}, errConnection
	}
	c := &Conn{client: client, database: t.Database, guard: t.Guard}
	info, err := c.verify(ctx)
	if err != nil {
		c.Close(ctx)
		return nil, engine.Info{}, connectError(ctx, err)
	}
	info.User = t.Username
	info.Latency = time.Since(start).Milliseconds()
	return c, info, nil
}

func clientOptions(ctx context.Context, t profiles.Target) (*options.ClientOptions, error) {
	o := options.Client()
	if t.MongoDB.SRV {
		u := url.URL{Scheme: "mongodb+srv", Host: t.Host, Path: "/", RawQuery: "tls=" + strconv.FormatBool(t.TLS)}
		// This looks up the servers and has no timeout of its own.
		found := make(chan error, 1)
		go func() { found <- o.ApplyURI(u.String()).Validate() }()
		select {
		case err := <-found:
			if err != nil {
				return nil, errSRVLookup
			}
		case <-ctx.Done():
			return nil, errSRVLookup
		}
	} else {
		o.SetHosts([]string{net.JoinHostPort(t.Host, strconv.Itoa(int(t.Port)))})
		// Otherwise the driver switches to the addresses that the replica set uses internally.
		o.SetDirect(t.MongoDB.ReplicaSet == "")
	}
	if t.MongoDB.ReplicaSet != "" {
		o.SetReplicaSet(t.MongoDB.ReplicaSet)
	}
	if t.TLS {
		config, err := t.TLSConfig()
		if err != nil {
			return nil, err
		}
		config.ServerName = "" // The driver fills in the name of each server that it connects to.
		o.SetTLSConfig(config)
	}
	if !t.MongoDB.SRV {
		if err := dial(ctx, o); err != nil {
			return nil, connectError(ctx, err)
		}
	}
	if t.Username != "" {
		o.SetAuth(options.Credential{Username: t.Username, Password: t.Password, AuthSource: t.MongoDB.AuthSource})
	}
	return o.SetAppName("Rilo").
		SetServerSelectionTimeout(t.ConnectTimeout()).
		SetConnectTimeout(t.ConnectTimeout()).
		// Streaming would keep a second monitoring connection for every tab.
		SetServerMonitoringMode(options.ServerMonitoringModePoll).
		SetMaxPoolSize(samplers).
		SetMaxConnIdleTime(time.Minute), nil
}

// dial reports a wrong address or certificate at once. The driver retries until its timeout and hides the cause.
func dial(ctx context.Context, o *options.ClientOptions) error {
	var conn net.Conn
	var err error
	if o.TLSConfig != nil {
		conn, err = (&tls.Dialer{Config: o.TLSConfig}).DialContext(ctx, "tcp", o.Hosts[0])
	} else {
		conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", o.Hosts[0])
	}
	if err != nil {
		return err
	}
	return conn.Close()
}

func (c *Conn) verify(ctx context.Context) (engine.Info, error) {
	info := engine.Info{Database: c.database, Schema: c.database}
	if _, err := c.documents(ctx, c.database, prepare(commandCollections)); err != nil {
		return info, err
	}
	var build struct{ Version string }
	if err := c.client.Database(admin).RunCommand(ctx, prepare(commandVersion)).Decode(&build); err != nil {
		return info, err
	}
	info.Version = build.Version
	return info, nil
}

func connectError(ctx context.Context, err error) error {
	var cert *tls.CertificateVerificationError
	var dns *net.DNSError
	if e, ok := errors.AsType[mongo.CommandError](err); ok && e.Code > 0 {
		switch e.Code {
		case codeAuthentication, codeAtlas:
			return errAuthentication
		case codeUnauthorized:
			return errLoginRequired
		default:
			return fmt.Errorf("%w (%d)", errServerRejected, e.Code)
		}
	}
	switch {
	case errors.As(err, &cert):
		return errCertificate
	case errors.As(err, &dns):
		return errHostLookup
	case ctx.Err() != nil || mongo.IsTimeout(err):
		return errConnectTimeout
	default:
		return errConnection
	}
}

// Close releases the connections.
func (c *Conn) Close(ctx context.Context) {
	c.closed = true
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer stop()
	_ = c.client.Disconnect(ctx)
}

// Closed reports whether Close was called. The driver replaces a lost connection.
func (c *Conn) Closed() bool { return c.closed }

// InTransaction is always false, because Rilo does not start transactions.
func (c *Conn) InTransaction() bool { return false }

// Append is not available. CSV has no types, and MongoDB would keep every value as text.
func (c *Conn) Append(context.Context, string, []string, iter.Seq2[[]string, error]) (int, error) {
	return 0, errImport
}

// Run executes the commands in order and stops at the first error.
func (c *Conn) Run(ctx context.Context, statements []string, sink *engine.Sink, readOnly bool) (out engine.Outcome) {
	start := time.Now()
	defer func() {
		out.Elapsed = time.Since(start).Milliseconds()
		out.Tx = "I"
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
		command, err := parse(statement)
		if err != nil {
			out.Error = where + engine.Sentence(err.Error()) + earlier
			return out
		}
		write := writes(command)
		if (c.guard || readOnly) && write {
			out.Error = where + "Read-only mode blocks writes. Only commands that read, such as find and aggregate, can run." + earlier
			return out
		}
		// The driver could still send a command that is cancelled beforehand, see withoutDeadline.
		if ctx.Err() != nil {
			out.Error = where + engine.Sentence(describe(ctx, ctx.Err())) + earlier
			return out
		}
		result, err := c.run(ctx, command, sink)
		if len(result.Rows) > 0 || err == nil {
			out.Add(result)
		}
		if err != nil {
			out.Error = where + engine.Sentence(describe(ctx, err))
			if ctx.Err() != nil && write {
				out.Error += " MongoDB keeps the changes it already made."
				if errors.Is(err, errStillRunning) {
					out.Error += " The server did not confirm the stop, so the command may still be running."
				}
			}
			out.Error += earlier
			return out
		}
	}
	return out
}

func (c *Conn) run(ctx context.Context, command bson.D, sink *engine.Sink) (engine.Result, error) {
	name := command[0].Key
	result := engine.Result{Documents: true, Columns: []engine.Column{{Name: "document", Type: "Extended JSON"}}, Rows: [][]*string{}, Tag: name}
	database := c.database
	// The protocol names the database in the command itself.
	if i := slices.IndexFunc(command, func(e bson.E) bool { return e.Key == "$db" }); i >= 0 {
		if database, _ = command[i].Value.(string); database == "" || i == 0 {
			return result, errDatabase
		}
		command = slices.Delete(command, i, i+1)
	}
	session, err := c.client.StartSession()
	if err != nil {
		return result, err
	}
	defer session.EndSession(context.WithoutCancel(ctx))
	db := c.client.Database(database)
	endless, stop := withoutDeadline(ctx)
	defer stop()
	inSession := mongo.NewSessionContext(endless, session)
	if returnsCursor(command) {
		command = firstBatch(command, sink.Want(0))
		err = c.each(inSession, db, command, sink.Want(0), func(document bson.Raw) (bool, error) {
			if sink.Skip() {
				return true, nil
			}
			row, e := text(document)
			return e == nil && sink.Keep(&result, []*string{&row}), e
		})
		result.Tag += fmt.Sprintf(" %d", len(result.Rows))
	} else {
		var reply bson.Raw
		reply, err = db.RunCommand(inSession, command).Raw()
		// Some documents of a failed write can be stored. The reply counts them.
		if _, partly := errors.AsType[mongo.WriteException](err); err == nil || partly {
			var document bson.D
			if e := bson.Unmarshal(reply, &document); e != nil {
				return result, e
			}
			row, e := text(answer(document))
			if e != nil {
				return result, e
			}
			sink.Keep(&result, []*string{&row})
			if err == nil {
				err = bulkErrors(reply)
			}
		}
	}
	if ctx.Err() != nil {
		// The server stops reads by itself once the connection is gone, but not writes.
		if c.kill(ctx, session) != nil {
			err = errors.Join(err, errStillRunning)
		}
	}
	return result, err
}

// bulkErrors returns the failed writes of a bulkWrite. The server lists them in a successful reply.
func bulkErrors(reply bson.Raw) error {
	if n, _ := reply.Lookup("nErrors").AsInt64OK(); n == 0 {
		return nil
	}
	var bulk struct {
		Cursor struct {
			FirstBatch []struct {
				OK      float64
				Index   int `bson:"idx"`
				Code    int
				Message string `bson:"errmsg"`
			} `bson:"firstBatch"`
		}
	}
	if err := bson.Unmarshal(reply, &bulk); err != nil {
		return err
	}
	var failed mongo.WriteException
	for _, w := range bulk.Cursor.FirstBatch {
		if w.OK == 0 {
			failed.WriteErrors = append(failed.WriteErrors, mongo.WriteError{Index: w.Index, Code: w.Code, Message: w.Message})
		}
	}
	// They can be in a later batch of a long list.
	if len(failed.WriteErrors) == 0 {
		return errBulkWrite
	}
	return failed
}

// withoutDeadline returns a context that ends with ctx but hides its deadline.
// The driver would add it as maxTimeMS, and the server refuses a command that already has one.
func withoutDeadline(ctx context.Context) (context.Context, context.CancelFunc) {
	endless, cancel := context.WithCancel(context.WithoutCancel(ctx))
	release := context.AfterFunc(ctx, cancel)
	return endless, func() {
		release()
		cancel()
	}
}

// answer drops the bookkeeping that replica sets add to replies.
func answer(reply bson.D) bson.D {
	return slices.DeleteFunc(reply, func(e bson.E) bool {
		return slices.Contains([]string{"$clusterTime", "operationTime", "opTime", "electionId"}, e.Key)
	})
}

// firstBatch requests size documents in the first reply of a find or aggregate, unless the command has its own size.
// The server chooses how many if size is 0. An aggregate also gets the cursor that it needs.
func firstBatch(command bson.D, size int) bson.D {
	batch := bson.D{}
	if size > 0 {
		batch = bson.D{{Key: "batchSize", Value: int32(size)}} //nolint:gosec // At most the largest page that App.Page asks for.
	}
	switch command[0].Key {
	case find:
		if _, ok := field(command, "batchSize"); !ok {
			return append(command, batch...)
		}
	case aggregate:
		i := slices.IndexFunc(command, func(e bson.E) bool { return e.Key == "cursor" })
		if i < 0 {
			return append(command, bson.E{Key: "cursor", Value: batch})
		}
		if own, ok := command[i].Value.(bson.D); ok && len(own) == 0 {
			command[i].Value = batch
		}
	}
	return command
}

func returnsCursor(command bson.D) bool {
	switch command[0].Key {
	case find, "listCollections", "listIndexes":
		return true
	case aggregate:
		_, explained := field(command, "explain")
		return !explained
	}
	return false
}

// each calls keep for every document of a cursor until it returns false. It requests batch of them at a time,
// or as many as fit into a reply if batch is 0.
func (c *Conn) each(ctx context.Context, db *mongo.Database, command bson.D, batch int, keep func(bson.Raw) (bool, error)) error {
	cursor, err := db.RunCommandCursor(ctx, command)
	if err != nil {
		return err
	}
	defer func() {
		closing, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		_ = cursor.Close(closing)
	}()
	cursor.SetBatchSize(int32(batch)) //nolint:gosec // At most the largest page that App.Page asks for.
	for cursor.Next(ctx) {
		if more, e := keep(cursor.Current); !more || e != nil {
			return e
		}
	}
	return cursor.Err()
}

// documents returns the whole answer of a metadata command.
func (c *Conn) documents(ctx context.Context, database string, command bson.D) ([]bson.Raw, error) {
	var list []bson.Raw
	err := c.each(ctx, c.client.Database(database), command, 1000, func(document bson.Raw) (bool, error) {
		list = append(list, append(bson.Raw{}, document...))
		return true, nil
	})
	return list, err
}

// kill stops what still runs in the session. Free Atlas clusters refuse killSessions, but every user may stop their own operations.
func (c *Conn) kill(ctx context.Context, session *mongo.Session) error {
	// A distant server needs seconds for the new connection alone.
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	// Atlas replaces session IDs, so this lists itself in the same session to learn the ID there.
	marker := session.ID().Lookup("id")
	listing := append(prepare(commandOwn), bson.E{Key: "comment", Value: marker})
	list, err := c.documents(mongo.NewSessionContext(ctx, session), admin, listing)
	if err != nil {
		return err
	}
	itself := func(operation bson.Raw) bool { return operation.Lookup("command", "comment").Equal(marker) }
	i := slices.IndexFunc(list, itself)
	if i < 0 {
		return errStillRunning
	}
	id := list[i].Lookup("lsid", "id")
	// Without it, the operations of others without a session would match.
	if id.IsZero() {
		return errStillRunning
	}
	for _, operation := range list {
		if !itself(operation) && operation.Lookup("lsid", "id").Equal(id) {
			command := append(prepare(commandKill), bson.E{Key: "op", Value: operation.Lookup("opid")})
			err = errors.Join(err, c.client.Database(admin).RunCommand(ctx, command).Err())
		}
	}
	return err
}

// Activity lists the operations that run on the connected server.
func (c *Conn) Activity(ctx context.Context) (out engine.Outcome) {
	start := time.Now()
	list, err := c.documents(ctx, admin, prepare(commandRunning))
	if e, ok := errors.AsType[mongo.CommandError](err); ok && (e.Code == codeUnauthorized || e.Code == codeAtlas) {
		list, err = c.documents(ctx, admin, prepare(commandOwnRunning))
	}
	if err != nil {
		out.Error = engine.Sentence(describe(ctx, err))
		return out
	}
	r := engine.Result{Rows: [][]*string{}}
	names := []string{"user", "client", "app", "seconds", "operation", "namespace", "command"}
	for _, name := range names {
		r.Columns = append(r.Columns, engine.Column{Name: name})
	}
	preview := engine.NewPreview(500)
	for _, operation := range list {
		row := make([]*string, len(names))
		for i, name := range names {
			value := operation.Lookup(name)
			if value.IsZero() {
				continue
			}
			s, ok := value.StringValueOK()
			if n, number := value.AsInt64OK(); number {
				s = strconv.FormatInt(n, 10)
			} else if !ok {
				s = value.String()
			}
			row[i] = &s
		}
		if !preview.Keep(&r, row) {
			break
		}
	}
	out.Results = []engine.Result{r}
	out.Elapsed = time.Since(start).Milliseconds()
	return out
}

// text renders a document as Extended JSON.
func text(document any) (string, error) {
	data, err := bson.MarshalExtJSONIndent(document, false, false, "", "  ")
	// A string can hold any bytes.
	return strings.ToValidUTF8(string(data), "\uFFFD"), err
}

// describe returns the message of a failed command.
func describe(ctx context.Context, err error) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "Statement cancelled after timeout"
	case ctx.Err() != nil:
		return "Statement cancelled"
	}
	if e, ok := errors.AsType[mongo.WriteException](err); ok {
		return describeWrite(e)
	}
	if e, ok := errors.AsType[mongo.CommandError](err); ok && e.Code > 0 {
		return fmt.Sprintf("%d · %s", e.Code, e.Message)
	}
	if errors.Is(err, errDatabase) || errors.Is(err, errBulkWrite) {
		return err.Error()
	}
	return "Request interrupted. Outcome unknown"
}

func describeWrite(e mongo.WriteException) string {
	var parts []string
	for i, w := range e.WriteErrors {
		if i == 5 {
			parts = append(parts, fmt.Sprintf("%d more errors", len(e.WriteErrors)-i))
			break
		}
		parts = append(parts, fmt.Sprintf("Write %d: %d · %s", w.Index+1, w.Code, w.Message))
	}
	if w := e.WriteConcernError; w != nil {
		parts = append(parts, fmt.Sprintf("The write is stored but not confirmed as requested: %d · %s", w.Code, w.Message))
	}
	return strings.Join(parts, ". ")
}
