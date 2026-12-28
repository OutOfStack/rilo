package clickhouse

import (
	"context"
	"errors"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/outofstack/rilo/internal/engine"
)

var errObjectMissing = errors.New("object no longer exists. Refresh the list")

const (
	userDatabases  = " NOT IN ('system', 'information_schema', 'INFORMATION_SCHEMA')"
	queryDatabases = "SELECT name FROM system.databases WHERE name" + userDatabases + " ORDER BY name"
	// Materialized views keep their rows in tables named .inner.view or .inner_id.uuid.
	queryTables = `SELECT database, name, multiIf(engine = 'View', 'v', engine LIKE '%View', 'm', engine = 'Dictionary', 'f', 'r')
 FROM system.tables WHERE database` + userDatabases + ` AND NOT match(name, '^[.]inner(_id)?[.]') ORDER BY database, name`
	queryColumns = "SELECT database, table, name FROM system.columns WHERE database" + userDatabases + " ORDER BY database, table, position"

	ofObject           = " WHERE database = {database:String} AND table = {table:String}"
	queryObjectKeys    = "SELECT primary_key, sorting_key, partition_key, sampling_key FROM system.tables" + ofObject
	queryObjectColumns = "SELECT name, type, default_kind, default_expression FROM system.columns" + ofObject + " ORDER BY position"
	// Needs a quoted name. As a parameter, a name with a backslash is not found.
	queryObjectDDL     = "SHOW CREATE TABLE "
	queryObjectIndexes = "SELECT name, expr, type_full, granularity FROM system.data_skipping_indices" + ofObject + " ORDER BY name"
)

// Catalog lists the databases of the server with their tables, views and columns.
func (c *Conn) Catalog(ctx context.Context) ([]engine.Relation, error) {
	databases, err := c.rows(ctx, queryDatabases)
	if err != nil {
		return nil, err
	}
	tables, err := c.rows(ctx, queryTables)
	if err != nil {
		return nil, err
	}
	columns, err := c.rows(ctx, queryColumns)
	if err != nil {
		return nil, err
	}
	names := map[[2]string][]string{}
	for _, r := range columns {
		key := [2]string{r[0], r[1]}
		names[key] = append(names[key], r[2])
	}
	members := map[string][]engine.Relation{}
	for _, r := range tables {
		members[r[0]] = append(members[r[0]], engine.Relation{Schema: r[0], Name: r[1], Kind: r[2], Columns: names[[2]string{r[0], r[1]}]})
	}
	list := []engine.Relation{}
	for _, r := range databases {
		if len(members[r[0]]) == 0 {
			// An entry without a name keeps an empty database visible.
			list = append(list, engine.Relation{Schema: r[0]})
		}
		list = append(list, members[r[0]]...)
	}
	return list, nil
}

// Details reads columns, keys and skipping indexes, and the SQL that created the object.
func (c *Conn) Details(ctx context.Context, obj engine.Relation) (engine.Details, error) {
	// The page joins these lists and fails on null.
	d := engine.Details{Names: []string{}, Constraints: []string{}, Indexes: []string{}}
	object := []any{ch.Named("database", obj.Schema), ch.Named("table", obj.Name)}
	keys, err := c.rows(ctx, queryObjectKeys, object...)
	if err != nil {
		return d, err
	}
	if len(keys) == 0 {
		return d, errObjectMissing
	}
	for i, label := range []string{"PRIMARY KEY", "ORDER BY", "PARTITION BY", "SAMPLE BY"} {
		if key := keys[0][i]; key != "" {
			d.Constraints = append(d.Constraints, label+" ("+key+")")
		}
	}
	columns, err := c.rows(ctx, queryObjectColumns, object...)
	if err != nil {
		return d, err
	}
	for _, r := range columns {
		name := Quote(r[0])
		d.Fields = append(d.Fields, name+" "+r[1])
		column := name + " " + r[1]
		if r[2] != "" {
			column += " " + r[2] + " " + r[3]
		}
		d.Columns = append(d.Columns, column)
		// The server computes these and refuses values for them.
		if r[2] != "MATERIALIZED" && r[2] != "ALIAS" {
			d.Names = append(d.Names, name)
		}
	}
	ddl, err := c.rows(ctx, queryObjectDDL+Quote(obj.Schema, obj.Name))
	if err != nil {
		return d, err
	}
	d.DDL = ddl[0][0] + ";"
	// Only some users can read this table. The DDL lists the indexes too.
	indexes, err := c.rows(ctx, queryObjectIndexes, object...)
	if err != nil {
		d.Indexes = []string{"Not visible to this user. See Generate SQL → DDL."}
	}
	for _, r := range indexes {
		d.Indexes = append(d.Indexes, "INDEX "+Quote(r[0])+" "+r[1]+" TYPE "+r[2]+" GRANULARITY "+r[3])
	}
	return d, ctx.Err()
}
