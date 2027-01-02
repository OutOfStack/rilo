---
name: add-engine
description: Requirements and file list for adding a database engine to Rilo. Use before planning or writing support for a new database, or when a shared feature must reach every engine.
---

# Add a database engine

This page replaces a study of the existing engines. Read it, [engine.go](../../../internal/engine/engine.go) and the `Engine` interface in [engines.ts](../../../frontend/src/engines.ts). Then open only the engine closest to the new one:

| The new database | Copy from |
| --- | --- |
| SQL with transactions | [vertica](../../../internal/engine/vertica), or [postgres](../../../internal/engine/postgres) if it runs whole scripts |
| SQL without transactions | [clickhouse](../../../internal/engine/clickhouse) |
| A local file | [sqlite](../../../internal/engine/sqlite) |
| Wide-column, its own query language | [cassandra](../../../internal/engine/cassandra) |
| Documents | [mongodb](../../../internal/engine/mongodb) and [mongodb.ts](../../../frontend/src/mongodb.ts) |
| Keys and commands | [redis](../../../internal/engine/redis) and [redis.ts](../../../frontend/src/redis.ts) |
| The same protocol as an existing engine | Reuse its package under a second name, as ScyllaDB does |

## Decide first

Answer these from the official documentation and a test on a real server. Ask the user only about the ones marked with *.

1. Which versions are supported and tested? *
2. Which driver? Prefer the official one. Check on a real server that it keeps exact numbers and the order of fields, does not read whole results into memory, and can stop a running query. Give the reason in CONTRIBUTING.md if Rilo uses it only in part or not at all.
3. Are there transactions? Which statements end one by themselves?
4. How can the server itself refuse writes? If it cannot, which statements are known to only read?
5. How does a client limit the rows it gets, without changing the query?
6. How does a client stop a running statement, and what stays changed after that?
7. What separates statements? How do quotes, comments, letter case and reserved words work?
8. Can it import CSV? What happens to empty fields and to rows before a failed one?

## Requirements

Every item applies to every engine. If the database cannot do one, hide or disable the control, say why in the interface, and name the limit in the usage guide.

### Connection

- [ ] TLS is on by default and verifies the server. `ca_file` works. Turning TLS off works too.
- [ ] A wrong password, a missing database, a closed port and the wrong TLS setting each give their own clear message. No message contains the password.
- [ ] `Connect` verifies the database and returns the version, user, database, default schema and latency.
- [ ] Rilo connects only to the server that the user enters, unless a setting says otherwise.
- [ ] `connect_timeout_seconds`, `query_timeout_seconds` and `idle_timeout_minutes` work. They are in the template of every engine.
- [ ] Other settings go in the advanced TOML file under a section with the name of the engine, with a comment and a default. Add one only if some servers cannot be used without it.
- [ ] Each query tab has its own session and keeps its state. `Closed` reports a lost session, so that the next run does not silently lose settings or temporary tables.

### Running queries

- [ ] `statements` in engines.ts divides a run into what the server accepts. An error names the number of the statement, and the later ones do not run.
- [ ] The error shows the code and position of the server, if it has them.
- [ ] **Cancel** and the time limit stop the statement on the server. If the server cannot confirm it, or a write can still be applied, the message says so.
- [ ] `Outcome.Tx` and `InTransaction` are right after every run, also after a failed one. **Commit** and **Rollback** appear only if there are transactions.
- [ ] Values are exact: big integers, decimals, dates, binary data, and nested values. NULL is nil and differs from an empty string.
- [ ] A lost connection says that the outcome is unknown.

### Row limit, pages and export

- [ ] If a `SELECT` of the database can end in `LIMIT`, set `limits` in `drivers`. `Sink.Limit` then adds it to plain queries, also with writes enabled. Test that it breaks no special statement or function, and that no error names it. Never change the text of a query in another way.
- [ ] `Sink.Want` gives the number of rows to request. It is one more than the page needs, which shows whether there are more. 0 or the given default means all rows.
- [ ] For other queries, pass that number in the protocol if it has a field for it, and check that this does not slow down the query. PostgreSQL then stops using parallel workers, so Rilo stops the query instead.
- [ ] Stop reading once `Sink.Keep` returns false, and tell the server to stop unless `Sink.Limited` is true. Apart from a query with an added `LIMIT`, a statement that can write must run to its end.
- [ ] `App.Page` runs the query again with `readOnly` and skips the earlier rows. Without changes to the data, pages of a large table must fit together.
- [ ] **Export all rows** streams any number of rows without keeping them in memory, and ignores the time limit.
- [ ] CSV and JSON Lines work for export and copying. Documents offer only JSON Lines and set `Result.Documents`.
- [ ] **Copy row as INSERT** works through `insert` in engines.ts. Leave it out if the database has no such statement.

### Read-only mode

- [ ] It blocks every write, also one hidden in a `WITH`, a function or a script. Let the server enforce it where it can.
- [ ] Allow a list of known reads. Never try to list the writes.
- [ ] `Run` with `readOnly` blocks writes in a session with writes enabled. Pages and **Export all rows** rely on it.
- [ ] `writes` in engines.ts says what turning it off means.

### Objects and the editor

- [ ] `Catalog` returns every table and view with its `Columns`, without system schemas and values. Bound the list if it can be huge, and say so with `listed`.
- [ ] `Details` returns columns, constraints, indexes and the DDL. Rename or hide headings with `headings`. Functions, sequences, types and triggers are included if the database has them.
- [ ] The editor highlights the language and suggests keywords, schemas, tables and columns. [complete.ts](../../../frontend/src/complete.ts) follows the rules for quotes, letter case and reserved words.
- [ ] `preview` shows up to 50 rows. `drafts` that write do nothing until the user edits them.
- [ ] `alters` matches the statements after which the object list reloads.
- [ ] **Activity** lists sessions or running queries, and `activity` explains which. **Database info** lists users, roles and server facts. A part that the user may not read shows the message of the server and leaves the others intact.
- [ ] **Import CSV** works or is disabled. The question in `drivers` says how values are converted and what a failed import leaves. An error names the data row.

## Where it goes

Do not check for an engine anywhere else. Add a field to its description instead.

| File | What to add |
| --- | --- |
| `internal/engine/<name>/` | The `Conn`: `<name>.go` for the session, `catalog.go`, `overview.go` if it is long, `append.go` for CSV |
| [profiles.go](../../../internal/profiles/profiles.go) | The constant, `Options`, the template and an entry in `engines` |
| [app.go](../../../internal/app/app.go) | An entry in `drivers` |
| [engines.ts](../../../frontend/src/engines.ts) | An entry in `engines` with a badge of two letters |
| [scope.ts](../../../frontend/src/scope.ts), [complete.ts](../../../frontend/src/complete.ts) | Rules for splitting and quoting. A language that is not SQL gets its own file |
| `internal/app/<name>_test.go` | Tests on a real server, skipped without `RILO_TEST_<NAME>_PORT` |
| [export_all_test.go](../../../internal/app/export_all_test.go) | A case for `checkExport`. It covers export, pages, read-only reruns and cancel |
| [profiles_test.go](../../../internal/profiles/profiles_test.go) | The new settings |
| `frontend/test/` | Suggestions, statements, drafts and copied rows |
| [app.ts](../../../frontend/e2e/app.ts), [rilo.spec.ts](../../../frontend/e2e/rilo.spec.ts) | A disposable container and five UI cases |

The five UI cases are the same for every engine: connect, connection errors, browse with suggestions and import, read-only mode, and a script with an error and **Cancel**. Add their rows to [the ui-tests skill](../ui-tests/SKILL.md).

## Documentation

- [README.md](../../../README.md): the version table, the list of engines, badges, **Activity** and **Database info**, the connection form, and a short section.
- [The usage guide](../../../skills/rilo/SKILL.md): the versions, the badge and a section with the real workflow and every limit.
- [CONTRIBUTING.md](../../../CONTRIBUTING.md): the driver and its reason, and how to run the test server.
- [SECURITY.md](../../../SECURITY.md): what read-only mode misses, and what an interrupted write can leave.

## Before finishing

1. Run `make lint` and `make test`. Compare `git diff --stat` with the table above.
2. Run the Go tests against the oldest supported version and the newest one.
3. Time a query without a limit on a table with millions of rows, and page through it.
4. Try a user with few rights, a lost connection, and a cancelled write.
5. Run the new UI cases once.

When a feature is added that every engine must support, add it here in the same change.
