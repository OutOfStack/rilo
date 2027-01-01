// Package postgres runs queries and reads PostgreSQL metadata for the desktop client.
package postgres

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/outofstack/rilo/internal/engine"
)

const (
	// Extensions can bring hundreds of functions and types, so theirs are left out, as are the constructors of ranges.
	queryRelations = `WITH n AS (SELECT oid, nspname FROM pg_catalog.pg_namespace
 WHERE nspname !~ '^pg_' AND nspname <> 'information_schema' AND has_schema_privilege(oid,'USAGE')),
 made AS (SELECT classid, objid, deptype FROM pg_catalog.pg_depend WHERE deptype IN ('e','i'))
 SELECT nspname, coalesce(relname,''), coalesce(relkind::text,''),
 ARRAY(SELECT attname::text FROM pg_catalog.pg_attribute
 WHERE attrelid=c.oid AND attnum>0 AND NOT attisdropped ORDER BY attnum)
 FROM n LEFT JOIN pg_catalog.pg_class c ON relnamespace=n.oid AND relkind IN ('r','p','v','m','f')
 UNION ALL SELECT nspname, relname, 'sequence', '{}'
 FROM n JOIN pg_catalog.pg_class c ON relnamespace=n.oid AND relkind='S'
 AND NOT EXISTS (SELECT FROM made WHERE classid='pg_catalog.pg_class'::regclass AND objid=c.oid AND deptype='e')
 UNION ALL SELECT nspname, proname||'('||pg_get_function_identity_arguments(p.oid)||')', 'function', '{}'
 FROM n JOIN pg_catalog.pg_proc p ON pronamespace=n.oid AND prokind<>'a'
 AND NOT EXISTS (SELECT FROM made WHERE classid='pg_catalog.pg_proc'::regclass AND objid=p.oid)
 UNION ALL SELECT nspname, typname, 'type', '{}'
 FROM n JOIN pg_catalog.pg_type t ON typnamespace=n.oid AND (typtype IN ('e','d','r')
 OR EXISTS (SELECT FROM pg_catalog.pg_class c WHERE c.oid=typrelid AND relkind='c'))
 AND NOT EXISTS (SELECT FROM made WHERE classid='pg_catalog.pg_type'::regclass AND objid=t.oid)
 ORDER BY 1,2`
	queryFunction = `SELECT rtrim(pg_get_functiondef(p.oid),E'\n')||';'
 FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid=pronamespace
 WHERE prokind<>'a' AND nspname=$1 AND proname||'('||pg_get_function_identity_arguments(p.oid)||')'=$2`
	querySequence = `SELECT format(E'CREATE SEQUENCE %I.%I AS %s\n INCREMENT BY %s MINVALUE %s MAXVALUE %s\n START WITH %s CACHE %s%s;\n-- Last value: %s',
 schemaname, sequencename, data_type, increment_by, min_value, max_value, start_value, cache_size,
 CASE WHEN cycle THEN ' CYCLE' ELSE '' END, coalesce(last_value::text,'not used yet, or not visible to your role'))||
 coalesce((SELECT format(E'\n-- Belongs to %s.%I', refobjid::regclass, attname)
 FROM pg_catalog.pg_depend JOIN pg_catalog.pg_attribute ON attrelid=refobjid AND attnum=refobjsubid
 WHERE classid='pg_catalog.pg_class'::regclass AND refclassid=classid AND deptype IN ('a','i')
 AND objid=to_regclass(format('%I.%I',schemaname,sequencename))),'')
 FROM pg_catalog.pg_sequences WHERE schemaname=$1 AND sequencename=$2`
	queryType = `SELECT format(CASE typtype WHEN 'd' THEN 'CREATE DOMAIN %I.%I AS %s;' WHEN 'e' THEN 'CREATE TYPE %I.%I AS ENUM (%s);'
 WHEN 'r' THEN 'CREATE TYPE %I.%I AS RANGE (SUBTYPE = %s);' ELSE 'CREATE TYPE %I.%I AS (%s);' END, nspname, typname,
 CASE typtype WHEN 'e' THEN (SELECT string_agg(quote_literal(enumlabel),', ' ORDER BY enumsortorder)
 FROM pg_catalog.pg_enum WHERE enumtypid=t.oid)
 WHEN 'r' THEN (SELECT format_type(rngsubtype,NULL)||
 coalesce((SELECT format(', SUBTYPE_OPCLASS = %I.%I', s.nspname, o.opcname) FROM pg_catalog.pg_opclass o
 JOIN pg_catalog.pg_namespace s ON s.oid=o.opcnamespace WHERE o.oid=rngsubopc AND NOT o.opcdefault),'')||
 coalesce((SELECT format(', COLLATION = %I.%I', s.nspname, l.collname) FROM pg_catalog.pg_collation l
 JOIN pg_catalog.pg_namespace s ON s.oid=l.collnamespace JOIN pg_catalog.pg_type b ON b.oid=rngsubtype
 WHERE l.oid=rngcollation AND l.oid<>b.typcollation),'')||
 coalesce(', CANONICAL = '||nullif(rngcanonical::text,'-'),'')||
 coalesce(', SUBTYPE_DIFF = '||nullif(rngsubdiff::text,'-'),'')
 FROM pg_catalog.pg_range WHERE rngtypid=t.oid)
 WHEN 'd' THEN format_type(typbasetype,typtypmod)||coalesce(' DEFAULT '||typdefault,'')||
 CASE WHEN typnotnull THEN ' NOT NULL' ELSE '' END||
 coalesce((SELECT string_agg(' CONSTRAINT '||quote_ident(conname)||' '||pg_get_constraintdef(oid),'' ORDER BY conname)
 FROM pg_catalog.pg_constraint WHERE contypid=t.oid AND contype='c'),'')
 ELSE (SELECT string_agg(quote_ident(attname)||' '||format_type(atttypid,atttypmod),', ' ORDER BY attnum)
 FROM pg_catalog.pg_attribute WHERE attrelid=typrelid AND attnum>0 AND NOT attisdropped) END)
 FROM pg_catalog.pg_type t JOIN pg_catalog.pg_namespace n ON n.oid=typnamespace WHERE nspname=$1 AND typname=$2`
	queryObject = `SELECT relkind::text,
 ARRAY(SELECT quote_ident(attname)||' '||format_type(atttypid,atttypmod)
 FROM pg_catalog.pg_attribute WHERE attrelid=c.oid AND attnum>0 AND NOT attisdropped ORDER BY attnum),
 ARRAY(SELECT quote_ident(attname) FROM pg_catalog.pg_attribute
 WHERE attrelid=c.oid AND attnum>0 AND NOT attisdropped AND attgenerated='' AND attidentity<>'a' ORDER BY attnum),
 ARRAY(SELECT quote_ident(a.attname)||' '||format_type(a.atttypid,a.atttypmod)||
 CASE WHEN a.attgenerated <> '' THEN ' GENERATED ALWAYS AS ('||pg_get_expr(x.adbin,x.adrelid)||') '||
 CASE a.attgenerated WHEN 'v' THEN 'VIRTUAL' ELSE 'STORED' END
 WHEN a.attidentity='a' THEN ' GENERATED ALWAYS AS IDENTITY'
 WHEN a.attidentity='d' THEN ' GENERATED BY DEFAULT AS IDENTITY'
 WHEN x.adbin IS NOT NULL THEN ' DEFAULT '||pg_get_expr(x.adbin,x.adrelid) ELSE '' END||
 CASE WHEN a.attnotnull THEN ' NOT NULL' ELSE '' END
 FROM pg_catalog.pg_attribute a LEFT JOIN pg_catalog.pg_attrdef x ON x.adrelid=a.attrelid AND x.adnum=a.attnum
 WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped ORDER BY a.attnum),
 ARRAY(SELECT 'CONSTRAINT '||quote_ident(conname)||' '||pg_get_constraintdef(oid) FROM pg_catalog.pg_constraint
 WHERE conrelid=c.oid AND contype IN ('p','f','u','c','x') ORDER BY conname),
 ARRAY(SELECT pg_get_indexdef(indexrelid) FROM pg_catalog.pg_index WHERE indrelid=c.oid),
 ARRAY(SELECT pg_get_triggerdef(oid)||CASE tgenabled WHEN 'D' THEN ' -- disabled' ELSE '' END
 FROM pg_catalog.pg_trigger WHERE tgrelid=c.oid AND NOT tgisinternal ORDER BY tgname),
 CASE WHEN relkind IN ('m','v') THEN pg_get_viewdef(c.oid,true) ELSE '' END
 FROM pg_catalog.pg_class c WHERE c.oid=to_regclass($1)`
	// Sessions in this database without their query text.
	querySessions = `SELECT pid, usename AS username, application_name AS application,
 client_addr AS client, date_trunc('second',clock_timestamp()-backend_start) AS connected,
 coalesce(state, 'restricted') AS state,
 date_trunc('second',clock_timestamp()-state_change) AS "in state"
 FROM pg_catalog.pg_stat_activity
 WHERE datname=current_database() AND backend_type='client backend'
 ORDER BY pid`
	queryDatabase = `SELECT datname AS name, pg_get_userbyid(datdba) AS owner,
 pg_encoding_to_char(encoding) AS encoding, datcollate AS collation,
 pg_size_pretty(pg_database_size(oid)) AS size
 FROM pg_catalog.pg_database WHERE datname=current_database()`
	queryExtensions = `SELECT extname AS name, extversion AS version, nspname AS schema,
 obj_description(e.oid,'pg_extension') AS description
 FROM pg_catalog.pg_extension e JOIN pg_catalog.pg_namespace n ON n.oid=extnamespace ORDER BY 1`
	// The same membership can have several grantors.
	queryRoles = `SELECT rolname AS name, CASE WHEN rolcanlogin THEN 'yes' ELSE 'no' END AS login,
 concat_ws(', ', CASE WHEN rolsuper THEN 'SUPERUSER' END, CASE WHEN rolcreatedb THEN 'CREATEDB' END,
 CASE WHEN rolcreaterole THEN 'CREATEROLE' END, CASE WHEN rolreplication THEN 'REPLICATION' END,
 CASE WHEN rolbypassrls THEN 'BYPASSRLS' END) AS attributes,
 coalesce((SELECT string_agg(DISTINCT g.rolname::text, ', ' ORDER BY g.rolname::text) FROM pg_catalog.pg_auth_members m
 JOIN pg_catalog.pg_roles g ON g.oid=m.roleid WHERE m.member=r.oid),'') AS "member of",
 coalesce(rolvaliduntil::text,'') AS "password expires"
 FROM pg_catalog.pg_roles r WHERE rolname !~ '^pg_' ORDER BY 1`
)

var definitions = map[string]string{
	engine.KindFunction: queryFunction, engine.KindSequence: querySequence, engine.KindType: queryType,
}

// Catalog returns user schemas with their relations, functions, sequences and types, including empty schemas.
func (c *Conn) Catalog(ctx context.Context) ([]engine.Relation, error) {
	rows, err := c.pg.Query(ctx, queryRelations)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[engine.Relation])
}

// Details reads catalog metadata and prepares a DDL draft when supported.
func (c *Conn) Details(ctx context.Context, obj engine.Relation) (engine.Details, error) {
	var d engine.Details
	if query, ok := definitions[obj.Kind]; ok {
		return d, c.pg.QueryRow(ctx, query, obj.Schema, obj.Name).Scan(&d.DDL)
	}
	name := pgx.Identifier{obj.Schema, obj.Name}.Sanitize()
	var kind, view string
	err := c.pg.QueryRow(ctx, queryObject, name).Scan(&kind, &d.Fields, &d.Names, &d.Columns, &d.Constraints, &d.Indexes, &d.Triggers, &view)
	if err != nil {
		return d, err
	}
	switch kind {
	case "m", "v":
		prefix := "VIEW"
		if kind == "m" {
			prefix = "MATERIALIZED VIEW"
		}
		d.DDL = fmt.Sprintf("CREATE %s %s AS\n%s", prefix, name, view)
	case "r":
		parts := slices.Concat(d.Columns, d.Constraints)
		d.DDL = "-- Table draft only. Check dependencies, indexes and storage options.\nCREATE TABLE " + name + " (\n  " + strings.Join(parts, ",\n  ") + "\n);"
	}
	return d, nil
}

// Activity lists client sessions visible to the connected role.
func (c *Conn) Activity(ctx context.Context) engine.Outcome {
	return c.Run(ctx, []string{querySessions}, engine.NewPreview(500), true)
}

var overview = []engine.Query{{Name: "Database", SQL: queryDatabase}, {Name: "Extensions", SQL: queryExtensions}, {Name: "Roles", SQL: queryRoles}}

// Overview lists the extensions of the database and the roles of the server.
func (c *Conn) Overview(ctx context.Context) []engine.Section {
	return engine.Sections(overview, func(sql string) engine.Outcome { return c.Run(ctx, []string{sql}, engine.NewPreview(500), true) })
}
