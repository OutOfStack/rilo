# Rilo

Rilo is a compact desktop database client for Windows and macOS. Browse a schema, write SQL, and inspect results in one window. The active database, optional environment label, and read-only status stay visible while you work.

Rilo works with **PostgreSQL** and **ClickHouse** servers and **SQLite** files.

| Database | Supported | Tested with |
| --- | --- | --- |
| PostgreSQL | 15 or newer | 18 |
| ClickHouse | 25.3 or newer | 25.3, 26.8 |
| SQLite | SQLite 3 files | The SQLite version built into Rilo |

Older servers may work but are not tested.

[Usage guide](skills/rilo/SKILL.md) · [Build from source](CONTRIBUTING.md#build-and-run)

![Rilo showing tables and views together in the public schema, a five-line inventory query, and its ten matching rows](docs/images/workspace.png)

## Install on Windows

Download the `windows-x64-setup.exe` file from the [latest release](https://github.com/OutOfStack/rilo/releases/latest) and run it. It installs Rilo in `C:\Program Files\Rilo` and needs administrator rights. The installer is not signed yet, so Windows may show a SmartScreen warning. It downloads Microsoft's WebView2 runtime if Windows does not have it.

Uninstall Rilo from Windows Settings. Saved connections, settings, and SQL drafts stay in `%LOCALAPPDATA%\Rilo`.

For macOS, [build from source](CONTRIBUTING.md#build-and-run).

## Which query produced these rows?

Click **L1–5** beside **Results** in the example above to select the five lines that produced the grid. If you’ve edited the query since running it, **Earlier SQL** shows the original text and leaves your edits intact.

Drag the divider above **Results** to resize the grid, or focus it and use the up and down arrow keys. Double-click it to restore the default split.

- **Type less.** The editor suggests keywords, schemas, tables, views, and columns as you type.
- **Run just the selection.** Highlight SQL and press `Ctrl+Enter` on Windows or `⌘ Return` on macOS. With nothing selected, Rilo marks and runs the statement at the cursor. The arrow beside **Run** previews the whole script.
- **Find an object.** Press `Ctrl+P` or `⌘ P` to search by name. Tables, views (**V**), and materialized views (**MV**) appear together under each schema. Double-click to preview up to 50 rows.
- **Inspect or change data.** Open **…** on a table to see columns, constraints, and indexes, generate DDL or DML drafts, or import CSV. Each query tab has its own database session. **Activity** shows the sessions visible to your role on PostgreSQL and the running queries on ClickHouse.
- **Export the rows you see.** Save a result as CSV or JSON Lines. **Row limit** sets how many rows each result keeps, from the default 500 up to 10,000. A run keeps at most 20 MiB. Export includes only loaded rows.

## Connections

Rilo starts disconnected. **Databases** lists saved connections across hosts above the object tree. Click **+** to add one, or choose an entry to connect. The highlight follows the selected tab. **PG** marks PostgreSQL, **CH** ClickHouse, and **SL** SQLite. A filled badge is connected and an outlined one is not.

Open several databases and switch between their tabs without reconnecting. Each tab keeps its SQL, results, and transaction on its own database. Click the selected connection and choose **Disconnect** to end its sessions while keeping its tabs editable.

Rilo follows the light or dark theme of your system. Choose one yourself under **Settings → Theme**.

By default, Rilo disconnects a database after 30 minutes without database activity. Set `idle_timeout_minutes` in **Edit advanced file** to change this or use `0` to disable it. In **Settings**, you can also turn on **Disconnect the previous database when connecting to another**. Existing connections stay open while queries or transactions are in progress.

For PostgreSQL and ClickHouse, enter the host, port, database, and username. ClickHouse uses its HTTP port, usually 8443 with TLS or 8123 without. For SQLite, choose an existing database file. It needs no password. Encrypted files are not supported. **Alias** and **Environment** are optional. A blank alias follows the connection details, for example `Test · inventory @ db.example.com` or `inventory @ db.example.com`. Use **Test connection** before **Save & connect**.

**Use TLS** is on by default to encrypt traffic and verify the server. You can turn it off for any host or environment. This leaves traffic unencrypted. Changing TLS requires re-entering any remembered password.

**Read-only mode** is on by default. Choosing **Prod** turns it on again, and you can turn it off for any connection. It blocks writes and imports. Use a restricted database role to enforce permissions.

Saved passwords go in the operating system’s credential vault. **Edit advanced file** opens a per-connection TOML file for timeouts, custom certificates for servers, and PostgreSQL search paths.

ClickHouse has no transactions in Rilo. Every statement is final, and a CSV import that fails can leave the rows of earlier batches.

## SQL autosave

Rilo saves changed tabs as plain `.sql` files every three minutes and before quitting. Restarting restores the SQL offline. Click **Reconnect** to run it. Results and sessions stay in memory only. If the final save fails, Rilo asks before quitting without it. Opening Rilo again brings the existing window forward.

Choose **Settings → Choose folder…** to change where drafts are saved. Open drafts are copied to the new folder. Previous files stay in place. **Discard and close** deletes that tab’s file in the current folder. Any secrets you type into SQL are also saved, so choose a private location.

## Help that works offline

**Show usage guide** reveals the [Markdown guide](skills/rilo/SKILL.md) bundled with Rilo. Read it yourself or share it with an assistant. It contains no credentials, queries, or results and grants no database access.

## License

Rilo is available under the [MIT License](LICENSE). Each package includes the licenses of its dependencies in `THIRD-PARTY-NOTICES.txt`.
