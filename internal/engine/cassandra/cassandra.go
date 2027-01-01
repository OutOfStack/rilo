// Package cassandra runs CQL and reads metadata of Cassandra and ScyllaDB servers for the desktop client.
package cassandra

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	gocql "github.com/apache/cassandra-gocql-driver/v2"
	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/profiles"
)

var (
	errConsistency     = errors.New("unknown consistency in the advanced file. Use a level such as LOCAL_QUORUM or ONE")
	errKeyspaceMissing = errors.New("keyspace does not exist")
	errCertificate     = errors.New("TLS certificate verification failed. Check host and advanced ca_file")
	errHostLookup      = errors.New("host lookup failed")
	errConnectTimeout  = errors.New("connection timed out. Check host, port and Use TLS")
	errConnection      = errors.New("connection failed. Check host, port and Use TLS")
	errAuthentication  = errors.New("authentication failed")
	errLoginRequired   = errors.New("the server requires a username and password")
	errServerRejected  = errors.New("the server rejected connection")
	errLost            = errors.New("the connection was lost before the statement was sent")
	errMarkers         = errors.New("replace every ? and :name with a value")
	errLocal           = errors.New("the table exists only on the connected node")
)

const (
	queryVersion = "SELECT release_version FROM system.local"
	// Only ScyllaDB has this table. Its release_version is the version of Cassandra that it resembles.
	queryScyllaVersion = "SELECT version FROM system.versions"

	clientColumns       = "SELECT username, address, port, driver_name, driver_version, connection_stage, protocol_version, ssl_enabled"
	queryClients        = clientColumns + ", request_count FROM system_views.clients"
	queryScyllaClients  = clientColumns + ", scheduling_group, shard_id FROM system.clients"
	queryKeyspaceList   = "SELECT keyspace_name, durable_writes, replication FROM system_schema.keyspaces"
	queryConnectedNode  = "SELECT cluster_name, data_center, rack, broadcast_address, release_version, partitioner FROM system.local"
	queryOtherNodes     = "SELECT peer, data_center, rack, release_version FROM system.peers"
	queryRoles          = "LIST ROLES"
	queryAllPermissions = "LIST ALL PERMISSIONS"
)

// Both servers support it. ScyllaDB has no newer one.
const protocol = 4

// pageRows bounds the rows of one response.
const pageRows = 1000

// metadataRows is larger, because names and types are small.
const metadataRows = 5000

// Conn runs one statement at a time over connections to a single node.
type Conn struct {
	session  *gocql.Session
	target   profiles.Target
	keyspace string // Changed by USE.
	scylla   bool
	closed   bool
}

// Connect verifies the server, the user and the keyspace.
func Connect(ctx context.Context, t profiles.Target) (*Conn, engine.Info, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, t.ConnectTimeout())
	defer cancel()
	c := &Conn{target: t}
	if err := c.use(ctx, t.Database); err != nil {
		return nil, engine.Info{}, err
	}
	info := engine.Info{User: t.Username, Database: t.Database, Schema: t.Database}
	rows, err := c.rows(ctx, queryScyllaVersion)
	c.scylla = err == nil && len(rows) == 1
	if !c.scylla {
		rows, err = c.rows(ctx, queryVersion)
	}
	if err != nil || len(rows) != 1 {
		c.Close(ctx)
		return nil, engine.Info{}, connectError(ctx, err)
	}
	// ScyllaDB adds the date and commit of the build.
	info.Version, _, _ = strings.Cut(rows[0][0], "-")
	info.Latency = time.Since(start).Milliseconds()
	return c, info, nil
}

// use replaces the session. The driver has no other way to change the keyspace.
func (c *Conn) use(ctx context.Context, keyspace string) error {
	session, err := open(ctx, c.target, keyspace)
	if err != nil {
		return connectError(ctx, err)
	}
	if c.session != nil {
		c.session.Close()
	}
	c.session, c.keyspace = session, keyspace
	return nil
}

func open(ctx context.Context, t profiles.Target, keyspace string) (*gocql.Session, error) {
	node := &node{address: net.JoinHostPort(t.Host, strconv.Itoa(int(t.Port))), timeout: t.ConnectTimeout()}
	if t.TLS {
		var err error
		if node.tls, err = t.TLSConfig(); err != nil {
			return nil, err
		}
	}
	// The dialer ignores this address and connects to the host of the profile, like the other engines.
	// The driver would otherwise look for more nodes at the addresses that the cluster uses internally.
	cluster := gocql.NewCluster("127.0.0.1")
	cluster.HostDialer, cluster.ConnectObserver = node, node
	cluster.DisableInitialHostLookup = true
	cluster.Events.DisableNodeStatusEvents = true
	cluster.Events.DisableTopologyEvents = true
	cluster.Events.DisableSchemaEvents = true
	cluster.Metadata.CacheMode = gocql.Disabled
	cluster.ProtoVersion = protocol
	cluster.Keyspace = keyspace
	cluster.NumConns = 1
	cluster.ConnectTimeout = t.ConnectTimeout()
	// Contexts end requests first. This only bounds a server that never answers.
	cluster.Timeout = t.QueryTimeout() + 10*time.Second
	cluster.ReconnectionPolicy = &gocql.ConstantReconnectionPolicy{MaxRetries: 1}
	cluster.MaxWaitSchemaAgreement = 10 * time.Second
	// A prepared SELECT * would otherwise be read with the old columns after ALTER TABLE.
	cluster.DisableSkipMetadata = true
	cluster.Authenticator = noLogin{}
	if t.Username != "" {
		cluster.Authenticator = gocql.PasswordAuthenticator{Username: t.Username, Password: t.Password}
	}
	var err error
	if cluster.Consistency, err = gocql.ParseConsistencyWrapper(t.Cassandra.Consistency); err != nil {
		return nil, errConsistency
	}

	return create(ctx, cluster, node)
}

// create stops waiting when the context ends. The driver takes none here.
func create(ctx context.Context, cluster *gocql.ClusterConfig, node *node) (*gocql.Session, error) {
	type opened struct {
		session *gocql.Session
		err     error
	}
	done := make(chan opened, 1)
	go func() {
		s, e := cluster.CreateSession()
		done <- opened{s, e}
	}()
	select {
	case o := <-done:
		// The driver keeps only the text of the cause.
		if cause := node.cause(); o.err != nil && cause != nil {
			return nil, cause
		}
		// It connected, so only selecting the keyspace can have failed.
		if errors.Is(o.err, gocql.ErrNoConnectionsStarted) {
			return nil, errKeyspaceMissing
		}
		return o.session, o.err
	case <-ctx.Done():
		go func() {
			if o := <-done; o.session != nil {
				o.session.Close()
			}
		}()
		return nil, ctx.Err()
	}
}

// node connects to one address and remembers why it failed.
type node struct {
	address string
	tls     *tls.Config
	timeout time.Duration
	mu      sync.Mutex
	err     error
}

// DialHost implements gocql.HostDialer.
func (n *node) DialHost(ctx context.Context, _ *gocql.HostInfo) (*gocql.DialedHost, error) {
	ctx, cancel := context.WithTimeout(ctx, n.timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", n.address)
	if err != nil {
		return nil, err
	}
	return gocql.WrapTLS(ctx, conn, n.address, n.tls)
}

// ObserveConnect implements gocql.ConnectObserver.
func (n *node) ObserveConnect(o gocql.ObservedConnect) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.err = o.Err
}

func (n *node) cause() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.err
}

// noLogin answers a server that asks for a password when the profile has no username.
type noLogin struct{}

// Challenge implements gocql.Authenticator.
func (noLogin) Challenge([]byte) ([]byte, gocql.Authenticator, error) { //nolint:ireturn // The interface requires it.
	return nil, nil, errLoginRequired
}

// Success implements gocql.Authenticator.
func (noLogin) Success([]byte) error { return nil }

func connectError(ctx context.Context, err error) error {
	var cert *tls.CertificateVerificationError
	var dns *net.DNSError
	for _, known := range []error{errConsistency, errKeyspaceMissing, errLoginRequired} {
		if errors.Is(err, known) {
			return known
		}
	}
	if e, ok := errors.AsType[gocql.RequestError](err); ok {
		if e.Code() == gocql.ErrCodeCredentials {
			return errAuthentication
		}
		return fmt.Errorf("%w (%04x)", errServerRejected, e.Code())
	}
	switch {
	case errors.As(err, &cert):
		return errCertificate
	case errors.As(err, &dns):
		return errHostLookup
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, gocql.ErrTimeoutNoResponse):
		return errConnectTimeout
	default:
		return errConnection
	}
}

// Close releases the connections.
func (c *Conn) Close(context.Context) {
	c.closed = true
	c.session.Close()
}

// Closed reports whether Close was called. A lost connection is replaced by the next request.
func (c *Conn) Closed() bool { return c.closed }

// InTransaction is always false, because every statement is final.
func (c *Conn) InTransaction() bool { return false }

// Activity lists the clients of the connected node.
func (c *Conn) Activity(ctx context.Context) engine.Outcome {
	if c.scylla {
		return c.Run(ctx, []string{queryScyllaClients}, engine.NewPreview(500), false)
	}
	return c.Run(ctx, []string{queryClients}, engine.NewPreview(500), false)
}

var overview = []engine.Query{
	{Name: "Keyspaces", SQL: queryKeyspaceList}, {Name: "Connected node", SQL: queryConnectedNode}, {Name: "Other nodes", SQL: queryOtherNodes},
	{Name: "Roles", SQL: queryRoles}, {Name: "Permissions", SQL: queryAllPermissions},
}

// Overview lists the keyspaces, the nodes that the connected one knows, and the access rights.
func (c *Conn) Overview(ctx context.Context) []engine.Section {
	return engine.Sections(overview, func(cql string) engine.Outcome { return c.Run(ctx, []string{cql}, engine.NewPreview(500), false) })
}

var (
	// The server accepts one statement per request, so its first word tells whether it can write.
	guardedRead = regexp.MustCompile(`(?i)^\s*(select|list|describe|desc|use)\b`)
	useKeyspace = regexp.MustCompile(`(?i)^\s*use\s+(?:(\w+)|"((?:[^"]|"")+)")\s*;?\s*$`)
	firstWord   = regexp.MustCompile(`^\s*(\w+)`)
	// Every node has its own copy of these tables, so a level such as THREE would always fail.
	localKeyspaces = []string{"system", "system_schema", "system_views", "system_virtual_schema"}
)

// Run executes the statements in order and stops at the first error.
func (c *Conn) Run(ctx context.Context, statements []string, sink *engine.Sink, readOnly bool) (out engine.Outcome) {
	start := time.Now()
	defer func() {
		out.Elapsed = time.Since(start).Milliseconds()
		out.Tx = "I"
	}()
	if strings.TrimSpace(strings.Join(statements, "")) == "" {
		out.Error = "Select a statement to run."
		return out
	}
	for i, statement := range statements {
		where, earlier := "", ""
		if len(statements) > 1 {
			where = fmt.Sprintf("Statement %d: ", i+1)
		}
		if i > 0 {
			earlier = " Earlier statements ran."
		}
		if ctx.Err() != nil {
			out.Error = where + describe(ctx, ctx.Err()) + "." + earlier
			return out
		}
		reads := guardedRead.MatchString(statement)
		if (c.target.Guard || readOnly) && !reads {
			out.Error = where + "Read-only mode blocks writes. Only queries such as SELECT can run." + earlier
			return out
		}
		result, err := c.run(ctx, statement, sink)
		if err != nil {
			out.Error = where + describe(ctx, err) + "."
			if !reads && unsure(ctx, err) {
				out.Error += " The server may still apply it."
			}
			out.Error += earlier
			return out
		}
		out.Add(result)
	}
	return out
}

func (c *Conn) run(ctx context.Context, cql string, sink *engine.Sink) (engine.Result, error) {
	tag := ""
	if word := firstWord.FindStringSubmatch(cql); word != nil {
		tag = strings.ToUpper(word[1])
	}
	if match := useKeyspace.FindStringSubmatch(cql); match != nil {
		keyspace := strings.ToLower(match[1])
		if keyspace == "" {
			keyspace = strings.ReplaceAll(match[2], `""`, `"`)
		}
		return engine.Result{Columns: []engine.Column{}, Rows: [][]*string{}, Tag: tag}, c.use(ctx, keyspace)
	}
	result, err := c.query(ctx, cql, min(sink.Want(pageRows), pageRows), sink.Keep)
	result.Tag = tag
	if len(result.Columns) > 0 {
		result.Tag += fmt.Sprintf(" %d", len(result.Rows))
	}
	return result, err
}

// query calls each for every row until it returns false.
func (c *Conn) query(ctx context.Context, cql string, page int, each func(*engine.Result, []*string) bool, args ...any) (engine.Result, error) {
	result, err := c.send(ctx, cql, page, each, args)
	if !errors.Is(err, gocql.ErrNoConnections) || len(result.Columns) > 0 {
		return result, err
	}
	// Nothing was sent. The driver itself would connect again only after a while.
	if err = c.use(ctx, c.keyspace); err != nil {
		return result, fmt.Errorf("%w: %w", errLost, err)
	}
	return c.send(ctx, cql, page, each, args)
}

func (c *Conn) send(ctx context.Context, cql string, page int, each func(*engine.Result, []*string) bool, args []any) (engine.Result, error) {
	local := false
	start := func() *gocql.Iter {
		query := c.session.Bind(cql, func(info *gocql.QueryInfo) ([]any, error) {
			if len(info.Args) != len(args) {
				return nil, errMarkers
			}
			// Only the server knows for sure which table a statement reads. It is too late to change the level here.
			if !local && len(info.Rval) > 0 && slices.Contains(localKeyspaces, info.Rval[0].Keyspace) {
				local = true
				return nil, errLocal
			}
			return args, nil
		})
		if local {
			query.Consistency(gocql.One)
		}
		return query.PageSize(page).Prefetch(0).IterContext(ctx)
	}
	iter := start()
	if local {
		_ = iter.Close() // Nothing was sent.
		iter = start()
	}
	kinds := iter.Columns()
	result := engine.Result{Columns: make([]engine.Column, len(kinds)), Rows: [][]*string{}}
	var cells []*cell
	var into []any
	for i, k := range kinds {
		result.Columns[i] = engine.Column{Name: k.Name, Type: typeName(k.TypeInfo)}
		// The driver divides a tuple into its elements.
		n := 1
		if t, ok := k.TypeInfo.(gocql.TupleTypeInfo); ok {
			n = len(t.Elems)
		}
		for range n {
			v := &cell{}
			cells, into = append(cells, v), append(into, v)
		}
	}
	for len(kinds) > 0 && iter.Scan(into...) {
		row := make([]*string, len(kinds))
		rest := cells
		for i, k := range kinds {
			t, ok := k.TypeInfo.(gocql.TupleTypeInfo)
			if !ok {
				row[i], rest = rest[0].text, rest[1:]
				continue
			}
			row[i], rest = joinTuple(t, rest[:len(t.Elems)]), rest[len(t.Elems):]
		}
		if !each(&result, row) {
			break
		}
	}
	return result, iter.Close()
}

// joinTuple returns nil if every element is null, because the driver does not tell such a tuple from a null one.
func joinTuple(t gocql.TupleTypeInfo, cells []*cell) *string {
	parts := make([]string, len(cells))
	empty := true
	for i, c := range cells {
		parts[i] = c.literal(t.Elems[i])
		empty = empty && c.text == nil
	}
	if empty {
		return nil
	}
	text := tuple(parts)
	return &text
}

// rows returns the rows of a metadata query as text.
func (c *Conn) rows(ctx context.Context, cql string, args ...any) ([][]string, error) {
	var list [][]string
	_, err := c.query(ctx, cql, metadataRows, func(_ *engine.Result, row []*string) bool {
		values := make([]string, len(row))
		for i, v := range row {
			if v != nil {
				values[i] = *v
			}
		}
		list = append(list, values)
		return true
	}, args...)
	return list, err
}

// unsure tells whether the server may still apply a failed write. The protocol has no way to stop a request.
func unsure(ctx context.Context, err error) bool {
	e, ok := errors.AsType[gocql.RequestError](err)
	return ctx.Err() != nil || ok && slices.Contains([]int{gocql.ErrCodeWriteTimeout, gocql.ErrCodeWriteFailure, gocql.ErrCodeCASWriteUnknown}, e.Code())
}

// describe returns the message without its final period.
func describe(ctx context.Context, err error) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "Statement cancelled after timeout"
	case ctx.Err() != nil:
		return "Statement cancelled"
	case errors.Is(err, gocql.ErrUseStmt):
		return "Write USE with the name of one keyspace"
	}
	if e, ok := errors.AsType[gocql.RequestError](err); ok {
		// Errors about JSON end with a position in the parser.
		message, _, _ := strings.Cut(e.Message(), "\n at [Source")
		return fmt.Sprintf("%04x · %s", e.Code(), strings.TrimSuffix(message, "."))
	}
	for _, known := range []error{errKeyspaceMissing, errLost, errMarkers, errValue} {
		if errors.Is(err, known) {
			text := err.Error()
			return strings.ToUpper(text[:1]) + text[1:]
		}
	}
	return "Request interrupted. Outcome unknown"
}
