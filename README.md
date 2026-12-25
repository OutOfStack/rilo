# Rilo

Rilo is a compact desktop database client for Windows and macOS. Browse a schema, write SQL, and inspect results in one window. The active database, environment, and write guard stay visible while you work.

**PostgreSQL** is the only database engine supported in this release.

[Usage guide](skills/rilo/SKILL.md) · [Build from source](CONTRIBUTING.md#build-and-run)

![Rilo showing tables and views together in the public schema, a five-line inventory query, and its ten matching rows](docs/images/workspace.png)

## Which query produced these rows?

Click **L1–5** beside **Results** in the example above to select the five lines that produced the grid. If you’ve edited the query since running it, **Earlier SQL** shows the original text and leaves your edits intact.

- **Run just the selection.** Highlight SQL and press `Ctrl+Enter` on Windows or `⌘ Return` on macOS. With nothing selected, Rilo marks and runs the statement at the cursor. The arrow beside **Run** previews the whole script.
- **Find an object.** Press `Ctrl+P` or `⌘ P` to search by name. Tables, views (**V**), and materialized views (**MV**) appear together under each schema. Double-click to preview up to 50 rows.
- **Inspect or change data.** Open **…** on a table to see columns, constraints, and indexes, generate DDL or DML drafts, or import CSV. Each query tab has its own PostgreSQL session. **Activity** shows the sessions visible to your role.
- **Export the rows you see.** Save a result as CSV or JSON Lines. Rilo keeps up to 500 rows or 5 MiB across a run. Export includes only loaded rows.

## Connections

Each profile points to one database. Choose **Local**, **Test**, or **Prod**, enter your connection details, then use **Test connection** before **Save & connect**.

TLS verification and the write guard are on by default. **Prod** requires the guard, which runs one read statement at a time in a read-only transaction. Use a restricted database role to enforce permissions.

Saved passwords go in the operating system’s credential vault. **Edit advanced file** opens a per-connection TOML file for timeouts, custom certificates, and search paths.

## Help that works offline

**Show usage guide** reveals the [Markdown guide](skills/rilo/SKILL.md) bundled with Rilo. Read it yourself or share it with an assistant. It contains no credentials, queries, or results and grants no database access.
