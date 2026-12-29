package clickhouse

import (
	"context"
	"errors"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/outofstack/rilo/internal/engine"
)

var errObjectMissing = errors.New("object no longer exists. Refresh the list")

const (
	userDatabases = " NOT IN ('system', 'information_schema', 'INFORMATION_SCHEMA')"
	queryUsers    = `SELECT name, arrayStringConcat(arrayMap(a -> toString(a), auth_type), ', ') AS authentication,
 if(default_roles_all, 'all', arrayStringConcat(default_roles_list, ', ')) ||
 if(empty(default_roles_except), '', ' except ' || arrayStringConcat(default_roles_except, ', ')) AS "default roles", storage
 FROM system.users ORDER BY name`
	queryRoles = `SELECT r.name AS name,
 arrayStringConcat(arraySort(groupArray(coalesce(g.user_name, g.role_name))), ', ') AS "granted to", any(r.storage) AS storage
 FROM system.roles AS r LEFT JOIN system.role_grants AS g ON g.granted_role_name = r.name GROUP BY name ORDER BY name`
	queryGrants = `SELECT coalesce(user_name, role_name) AS "user or role", if(is_partial_revoke, 'REVOKE', 'GRANT') AS kind,
 coalesce(database, '*') || '.' || coalesce(table, '*') || if(isNull(column), '', ' (' || assumeNotNull(column) || ')') AS object,
 arrayStringConcat(arraySort(groupArray(toString(access_type))), ', ') AS access,
 if(grant_option, 'yes', 'no') AS "grant option"
 FROM system.grants GROUP BY user_name, role_name, is_partial_revoke, database, table, column, grant_option
 ORDER BY "user or role", object, kind`
	queryFunctions = "SELECT name, origin, create_query AS definition FROM system.functions WHERE origin != 'System' ORDER BY name"
	queryDisks     = `SELECT name, type, path, formatReadableSize(free_space) AS free, formatReadableSize(total_space) AS total
 FROM system.disks ORDER BY name`
	queryClusters = `SELECT cluster, shard_num AS shard, replica_num AS replica, host_name AS host, port
 FROM system.clusters ORDER BY cluster, shard_num, replica_num`

	// An empty database has one row without a table name.
	// Materialized views keep their rows in tables named .inner.view or .inner_id.uuid.
	queryTables = `SELECT d.name, t.name, multiIf(coalesce(t.name, '') = '', '', t.engine = 'View', 'v', t.engine LIKE '%View', 'm', t.engine = 'Dictionary', 'f', 'r')
 FROM system.databases AS d LEFT JOIN (SELECT database, name, engine FROM system.tables
 WHERE NOT match(name, '^[.]inner(_id)?[.]')) AS t ON t.database = d.name
 WHERE d.name` + userDatabases + ` ORDER BY d.name, t.name`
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
	list := make([]engine.Relation, len(tables))
	for i, r := range tables {
		list[i] = engine.Relation{Schema: r[0], Name: r[1], Kind: r[2], Columns: names[[2]string{r[0], r[1]}]}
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
		column := name + " " + r[1]
		d.Fields = append(d.Fields, column)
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
