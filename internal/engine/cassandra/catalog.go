package cassandra

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/outofstack/rilo/internal/engine"
)

var errObjectMissing = errors.New("object no longer exists. Refresh the list")

const (
	queryKeyspaces = "SELECT keyspace_name FROM system_schema.keyspaces"
	queryTables    = "SELECT keyspace_name, table_name FROM system_schema.tables"
	queryViews     = "SELECT keyspace_name, view_name FROM system_schema.views"
	queryIndexes   = "SELECT keyspace_name, index_name FROM system_schema.indexes"
	queryTypes     = "SELECT keyspace_name, type_name FROM system_schema.types"
	queryColumns   = "SELECT keyspace_name, table_name, column_name, kind, position, type, clustering_order FROM system_schema.columns"

	queryObjectColumns = queryColumns + " WHERE keyspace_name = ? AND table_name = ?"

	// These need a quoted name. The server accepts no parameters here.
	describeTable = "DESCRIBE TABLE "
	describeView  = "DESCRIBE MATERIALIZED VIEW "
	describeType  = "DESCRIBE TYPE "
)

var systemKeyspaces = []string{
	"system", "system_auth", "system_distributed", "system_schema", "system_traces", "system_views", "system_virtual_schema",
	"system_cluster_metadata", "system_distributed_everywhere", "system_replicated_keys",
}

// column is a row of queryColumns.
type column struct {
	keyspace, table, name, kind string
	position                    int
	cqlType, order              string
}

// columns returns them in the order of SELECT *.
func (c *Conn) columns(ctx context.Context, cql string, args ...any) ([]column, error) {
	rows, err := c.rows(ctx, cql, args...)
	list := make([]column, len(rows))
	for i, r := range rows {
		position, _ := strconv.Atoi(r[4])
		list[i] = column{r[0], r[1], r[2], r[3], position, r[5], r[6]}
	}
	kinds := []string{"partition_key", "clustering", "static", "regular"}
	slices.SortFunc(list, func(a, b column) int {
		return cmp.Or(cmp.Compare(a.keyspace, b.keyspace), cmp.Compare(a.table, b.table),
			cmp.Compare(slices.Index(kinds, a.kind), slices.Index(kinds, b.kind)),
			cmp.Compare(a.position, b.position), cmp.Compare(a.name, b.name))
	})
	return list, err
}

// Catalog lists the keyspaces of the cluster with their tables, views, columns and types.
func (c *Conn) Catalog(ctx context.Context) ([]engine.Relation, error) {
	columns, err := c.columns(ctx, queryColumns)
	if err != nil {
		return nil, err
	}
	names := map[[2]string][]string{}
	for _, v := range columns {
		key := [2]string{v.keyspace, v.table}
		names[key] = append(names[key], v.name)
	}
	hidden := map[[2]string]bool{}
	if c.scylla {
		indexes, e := c.rows(ctx, queryIndexes)
		if e != nil {
			return nil, e
		}
		// It keeps an index in a view of this name.
		for _, r := range indexes {
			hidden[[2]string{r[0], r[1] + "_index"}] = true
		}
	}
	var list []engine.Relation
	filled := map[string]bool{}
	for _, source := range []struct{ query, kind string }{{queryTables, "r"}, {queryViews, "m"}, {queryTypes, engine.KindType}} {
		rows, e := c.rows(ctx, source.query)
		if e != nil {
			return nil, e
		}
		for _, r := range rows {
			key := [2]string{r[0], r[1]}
			if slices.Contains(systemKeyspaces, r[0]) || source.kind == "m" && hidden[key] {
				continue
			}
			o := engine.Relation{Schema: r[0], Name: r[1], Kind: source.kind}
			if source.kind != engine.KindType {
				o.Columns = names[key]
				filled[r[0]] = true
			}
			list = append(list, o)
		}
	}
	keyspaces, err := c.rows(ctx, queryKeyspaces)
	if err != nil {
		return nil, err
	}
	for _, r := range keyspaces {
		if !filled[r[0]] && !slices.Contains(systemKeyspaces, r[0]) {
			list = append(list, engine.Relation{Schema: r[0]})
		}
	}
	slices.SortFunc(list, func(a, b engine.Relation) int {
		return cmp.Or(cmp.Compare(a.Schema, b.Schema), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Kind, b.Kind))
	})
	return list, nil
}

// Details reads columns, the primary key and indexes, and the CQL that created the object.
func (c *Conn) Details(ctx context.Context, obj engine.Relation) (engine.Details, error) {
	// The page joins these lists and fails on null.
	d := engine.Details{Names: []string{}, Constraints: []string{}, Indexes: []string{}}
	statement := map[string]string{"m": describeView, engine.KindType: describeType}[obj.Kind]
	if obj.Kind != engine.KindType {
		columns, err := c.columns(ctx, queryObjectColumns, obj.Schema, obj.Name)
		if err != nil {
			return d, errors.New(describe(ctx, err)) //nolint:err113 // The text comes from the server.
		}
		if len(columns) == 0 {
			return d, errObjectMissing
		}
		addColumns(&d, columns)
		if statement == "" {
			statement = describeTable
		}
	}
	rows, err := c.rows(ctx, statement+pgx.Identifier{obj.Schema, obj.Name}.Sanitize())
	if err != nil {
		return d, errors.New(describe(ctx, err)) //nolint:err113 // The text comes from the server.
	}
	// Each row has a keyspace, a kind, a name and a statement. Indexes follow their table, and in most versions its views too.
	statements := make([]string, len(rows))
	for i, r := range rows {
		statements[i] = strings.TrimSpace(r[3])
		if r[1] == "index" {
			d.Indexes = append(d.Indexes, statements[i])
		}
	}
	d.DDL = strings.Join(statements, "\n\n")
	return d, ctx.Err()
}

func addColumns(d *engine.Details, columns []column) {
	var partition, clustering, order []string
	ordered := false
	for _, v := range columns {
		name := pgx.Identifier{v.name}.Sanitize()
		text := name + " " + v.cqlType
		d.Names = append(d.Names, name)
		switch v.kind {
		case "partition_key":
			partition = append(partition, name)
		case "clustering":
			clustering = append(clustering, name)
			order = append(order, name+" "+strings.ToUpper(v.order))
			ordered = ordered || strings.EqualFold(v.order, "desc")
		case "static":
			text += " STATIC"
		}
		d.Fields = append(d.Fields, text)
	}
	d.Columns = d.Fields
	d.Keys = slices.Concat(partition, clustering)
	key := strings.Join(partition, ", ")
	if len(partition) > 1 {
		key = "(" + key + ")"
	}
	d.Constraints = append(d.Constraints, "PRIMARY KEY ("+strings.Join(append([]string{key}, clustering...), ", ")+")")
	if ordered {
		d.Constraints = append(d.Constraints, "CLUSTERING ORDER BY ("+strings.Join(order, ", ")+")")
	}
}
