package vertica

import (
	"context"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/outofstack/rilo/internal/engine"
)

const (
	// Functions of extensions written in C++, Java or Python have no definition in SQL, so they are left out.
	queryRelations = `SELECT schema_name, object_name, kind, column_name FROM (
 SELECT schema_name, '' AS object_name, '' AS kind, '' AS column_name, 0 AS position
 FROM v_catalog.schemata WHERE NOT is_system_schema
 UNION ALL SELECT t.table_schema, t.table_name,
 CASE WHEN t.table_definition <> '' THEN 'f' WHEN t.partition_expression <> '' THEN 'p' ELSE 'r' END,
 c.column_name, c.ordinal_position
 FROM v_catalog.tables t LEFT JOIN v_catalog.columns c ON c.table_id = t.table_id WHERE NOT t.is_system_table
 UNION ALL SELECT v.table_schema, v.table_name, 'v', c.column_name, c.ordinal_position
 FROM v_catalog.views v LEFT JOIN v_catalog.view_columns c ON c.table_id = v.table_id WHERE NOT v.is_system_view
 UNION ALL SELECT sequence_schema, sequence_name, 'sequence', '', 0
 FROM v_catalog.sequences WHERE COALESCE(identity_table_name, '') = ''
 UNION ALL SELECT schema_name, function_name || '(' || function_argument_type || ')', 'function', '', 0
 FROM v_catalog.user_functions WHERE procedure_type = 'Stored Procedure' OR function_definition LIKE 'RETURN %'
 ) o ORDER BY schema_name, object_name, kind, position`
	queryColumns = `SELECT QUOTE_IDENT(column_name), data_type,
 CASE WHEN is_identity THEN ' IDENTITY' ELSE '' END ||
 CASE WHEN column_default <> '' THEN ' DEFAULT ' || column_default ELSE '' END ||
 CASE WHEN column_set_using <> '' THEN ' SET USING ' || column_set_using ELSE '' END ||
 CASE WHEN is_nullable THEN '' ELSE ' NOT NULL' END, is_identity
 FROM v_catalog.columns WHERE table_schema = ? AND table_name = ? ORDER BY ordinal_position`
	queryViewColumns = `SELECT QUOTE_IDENT(column_name), data_type, '', false
 FROM v_catalog.view_columns WHERE table_schema = ? AND table_name = ? ORDER BY ordinal_position`
	// An unsegmented projection has a copy on every node.
	queryProjections = `SELECT DISTINCT QUOTE_IDENT(p.projection_schema) || '.' || QUOTE_IDENT(p.projection_name) ||
 CASE WHEN p.is_super_projection THEN ' superprojection' ELSE '' END ||
 CASE WHEN p.is_segmented THEN ' SEGMENTED BY ' || p.segment_expression ELSE ' UNSEGMENTED' END ||
 CASE WHEN p.is_up_to_date THEN '' ELSE ' -- not up to date' END ||
 CASE WHEN p.has_statistics THEN '' ELSE ' -- no statistics' END
 FROM v_catalog.projections p JOIN v_catalog.tables t ON t.table_id = p.anchor_table_id
 WHERE t.table_schema = ? AND t.table_name = ? ORDER BY 1`
	queryDefinition = "SELECT EXPORT_OBJECTS('', ?, false)"
	// Sessions without their query text.
	querySessions = `SELECT session_id, user_name AS username, client_type AS application, client_hostname AS client,
 node_name AS node, DATE_TRUNC('second', login_timestamp) AS connected,
 CASE WHEN current_statement <> '' THEN 'active' ELSE 'idle' END AS state, tls_version AS tls
 FROM v_monitor.sessions ORDER BY login_timestamp`
	queryDatabase = `SELECT database_name AS name, owner_name AS owner, start_time AS started, VERSION() AS version
 FROM v_catalog.databases`
	queryNodes = `SELECT node_name AS name, node_state AS state, node_address AS address, node_type AS type
 FROM v_catalog.nodes ORDER BY 1`
	queryUsers = `SELECT user_name AS name, CASE WHEN is_super_user THEN 'yes' ELSE 'no' END AS superuser,
 CASE WHEN is_locked THEN 'yes' ELSE 'no' END AS locked, all_roles AS roles, resource_pool AS "resource pool"
 FROM v_catalog.users ORDER BY 1`
	queryRoles  = `SELECT name, assigned_roles AS "assigned roles" FROM v_catalog.roles ORDER BY 1`
	queryGrants = `SELECT grantee, object_type AS type, object_schema AS schema, object_name AS object,
 privileges_description AS privileges, grantor FROM v_catalog.grants
 WHERE COALESCE(object_schema, '') NOT IN ('v_catalog', 'v_monitor', 'v_internal') ORDER BY 1, 2, 3, 4`
	queryPools = `SELECT name, memorysize AS memory, maxmemorysize AS "max memory", plannedconcurrency AS "planned concurrency",
 maxconcurrency AS "max concurrency", runtimecap AS "runtime cap", queuetimeout AS "queue timeout"
 FROM v_catalog.resource_pools ORDER BY is_internal, 1`
)

// constraintLine matches a constraint in the definition of a table. The catalog does not tell the order of its columns.
var constraintLine = regexp.MustCompile(`(?m)^(?:    |ALTER TABLE .+ ADD )(CONSTRAINT .+?)[,;]?$`)

// argumentDetail matches what EXPORT_OBJECTS does not accept in the arguments of a function: lengths and quoted names.
var argumentDetail = regexp.MustCompile(`\([\d, ]+\)|"(?:[^"]|"")*" `)

// Catalog returns user schemas with their tables, views, sequences, functions and procedures, including empty schemas.
func (c *Conn) Catalog(ctx context.Context) ([]engine.Relation, error) {
	rows, err := c.rows(ctx, 4, queryRelations)
	if err != nil {
		return nil, err
	}
	var list []engine.Relation
	for _, row := range rows {
		last := len(list) - 1
		if last < 0 || list[last].Schema != row[0] || list[last].Name != row[1] || list[last].Kind != row[2] {
			list = append(list, engine.Relation{Schema: row[0], Name: row[1], Kind: row[2]})
			last++
		}
		if row[3] != "" {
			list[last].Columns = append(list[last].Columns, row[3])
		}
	}
	return list, nil
}

// Details reads columns and projections, and the definition as Vertica exports it.
func (c *Conn) Details(ctx context.Context, obj engine.Relation) (engine.Details, error) {
	var d engine.Details
	name, args := obj.Name, ""
	if obj.Kind == engine.KindFunction {
		// ponytail: a quoted function name with a parenthesis in it is cut there and not found. The catalog would have to send both parts.
		if i := strings.IndexByte(name, '('); i > 0 {
			name, args = name[:i], argumentDetail.ReplaceAllString(name[i:], "")
		}
	}
	quoted := pgx.Identifier{obj.Schema, name}.Sanitize() + args
	definition, err := c.rows(ctx, 1, queryDefinition, quoted)
	if err == nil && len(definition) == 1 {
		d.DDL = strings.TrimSpace(definition[0][0])
	}
	if obj.Kind == engine.KindFunction || obj.Kind == engine.KindSequence {
		return d, err
	}
	if err != nil {
		// Vertica exports only what the user may see in full.
		d.DDL = "-- " + strings.ReplaceAll(err.Error(), "\n", " ")
	}
	query := queryColumns
	if obj.Kind == "v" {
		query = queryViewColumns
	}
	columns, err := c.rows(ctx, 4, query, obj.Schema, obj.Name)
	if err != nil {
		return d, err
	}
	for _, row := range columns {
		field := row[0] + " " + row[1]
		d.Fields = append(d.Fields, field)
		d.Columns = append(d.Columns, field+row[2])
		if row[3] != "t" {
			d.Names = append(d.Names, row[0])
		}
	}
	for _, m := range constraintLine.FindAllStringSubmatch(d.DDL, -1) {
		d.Constraints = append(d.Constraints, m[1])
	}
	if obj.Kind == "v" {
		return d, nil
	}
	projections, err := c.rows(ctx, 1, queryProjections, obj.Schema, obj.Name)
	for _, row := range projections {
		d.Indexes = append(d.Indexes, row[0])
	}
	return d, err
}

// Activity lists the client sessions visible to the user.
func (c *Conn) Activity(ctx context.Context) engine.Outcome {
	return c.Run(ctx, []string{querySessions}, engine.NewPreview(500), false)
}

var overview = []engine.Query{
	{Name: "Database", SQL: queryDatabase},
	{Name: "Nodes", SQL: queryNodes},
	{Name: "Users", SQL: queryUsers},
	{Name: "Roles", SQL: queryRoles},
	{Name: "Grants", SQL: queryGrants},
	{Name: "Resource pools", SQL: queryPools},
}

// Overview describes the database and its nodes, users, roles, grants and resource pools.
func (c *Conn) Overview(ctx context.Context) []engine.Section {
	return engine.Sections(overview, func(sql string) engine.Outcome { return c.Run(ctx, []string{sql}, engine.NewPreview(500), false) })
}
