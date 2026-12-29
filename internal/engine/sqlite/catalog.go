package sqlite

import (
	"context"
	"errors"

	"github.com/ncruces/go-sqlite3"
	"github.com/outofstack/rilo/internal/engine"
)

var errObjectMissing = errors.New("object no longer exists. Refresh the list")

const (
	queryFile = `SELECT format('%,d KB', page_count*page_size/1024) AS size,
 format('%,d KB', freelist_count*page_size/1024) AS unused, encoding, journal_mode AS "journal mode",
 user_version AS "user version"
 FROM pragma_page_count, pragma_page_size, pragma_freelist_count, pragma_encoding, pragma_journal_mode, pragma_user_version`
	queryRelations = `SELECT name, iif(type='view','v','r') FROM pragma_table_list
 WHERE schema='main' AND type IN ('table','view','virtual') AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY name`
	queryColumns   = "SELECT name FROM pragma_table_xinfo(?,'main') WHERE hidden<>1 ORDER BY cid"
	queryObjectDDL = "SELECT sql FROM main.sqlite_schema WHERE name=? AND type IN ('table','view')"
	// hidden is 2 or 3 for generated columns and 1 for the hidden columns of a virtual table.
	queryObjectColumns = `SELECT name, rtrim(' '||type), hidden, iif(hidden>1,' GENERATED ALWAYS','')||
 coalesce(' DEFAULT '||dflt_value,'')||iif("notnull",' NOT NULL','')
 FROM pragma_table_xinfo(?,'main') WHERE hidden<>1 ORDER BY cid`
	queryObjectConstraints = `SELECT 'PRIMARY KEY ('||group_concat(format('"%w"',name),', ' ORDER BY pk)||')'
 FROM pragma_table_info(?1,'main') WHERE pk HAVING count(*)
 UNION ALL SELECT 'UNIQUE ('||(SELECT group_concat(format('"%w"',name),', ' ORDER BY seqno) FROM pragma_index_info(l.name,'main'))||')'
 FROM pragma_index_list(?1,'main') l WHERE origin='u'
 UNION ALL SELECT format('FOREIGN KEY (%s) REFERENCES "%w"',group_concat(format('"%w"',"from"),', ' ORDER BY seq),"table")||
 coalesce(' ('||group_concat(format('"%w"',"to"),', ' ORDER BY seq)||')','')||
 iif(on_update='NO ACTION','',' ON UPDATE '||on_update)||iif(on_delete='NO ACTION','',' ON DELETE '||on_delete)
 FROM pragma_foreign_key_list(?1,'main') GROUP BY id`
	queryObjectIndexes  = "SELECT sql FROM main.sqlite_schema WHERE type='index' AND tbl_name=? AND sql IS NOT NULL ORDER BY name"
	queryObjectTriggers = "SELECT sql FROM main.sqlite_schema WHERE type='trigger' AND tbl_name=? COLLATE NOCASE ORDER BY name"
)

// Catalog lists the tables and views of the file with their columns.
func (c *Conn) Catalog(ctx context.Context) ([]engine.Relation, error) {
	defer c.db.SetInterrupt(c.db.SetInterrupt(ctx))
	rows, err := c.query(queryRelations)
	if err != nil {
		return nil, err
	}
	// An entry without a name keeps the schema visible in an empty file.
	list := []engine.Relation{{Schema: mainSchema}}
	for _, r := range rows {
		o := engine.Relation{Schema: mainSchema, Name: r[0], Kind: r[1]}
		// A view of a dropped table has no readable columns. Keep listing the rest.
		columns, _ := c.query(queryColumns, o.Name)
		for _, column := range columns {
			o.Columns = append(o.Columns, column[0])
		}
		list = append(list, o)
	}
	return list, ctx.Err()
}

// Details reads columns, keys and indexes, and the SQL that created the object.
func (c *Conn) Details(ctx context.Context, obj engine.Relation) (engine.Details, error) {
	defer c.db.SetInterrupt(c.db.SetInterrupt(ctx))
	d := engine.Details{Triggers: []string{}}
	ddl, err := c.query(queryObjectDDL, obj.Name)
	if err != nil {
		return d, err
	}
	if len(ddl) == 0 {
		return d, errObjectMissing
	}
	d.DDL = ddl[0][0] + ";"
	columns, err := c.query(queryObjectColumns, obj.Name)
	if err != nil {
		return d, err
	}
	for _, r := range columns {
		name := sqlite3.QuoteIdentifier(r[0])
		d.Fields = append(d.Fields, name+r[1])
		d.Columns = append(d.Columns, name+r[1]+r[3])
		if r[2] == "0" {
			d.Names = append(d.Names, name)
		}
	}
	for _, part := range []struct {
		list *[]string
		sql  string
	}{
		{&d.Constraints, queryObjectConstraints},
		{&d.Indexes, queryObjectIndexes},
		{&d.Triggers, queryObjectTriggers},
	} {
		rows, err := c.query(part.sql, obj.Name)
		if err != nil {
			return d, err
		}
		for _, r := range rows {
			*part.list = append(*part.list, r[0])
		}
	}
	return d, nil
}
