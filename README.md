# Rilo

Rilo is a compact desktop database client for Windows and macOS. Browse a schema, write SQL, and inspect results in one window. The active database, optional environment label, and read-only status stay visible while you work.

Rilo works with **PostgreSQL**, **ClickHouse**, **MongoDB**, **Cassandra**, **ScyllaDB**, **Vertica** and **Redis** servers and **SQLite** files.

| Database | Supported | Tested with |
| --- | --- | --- |
| PostgreSQL | 15 or newer | 18 |
| ClickHouse | 25.3 or newer | 25.3, 26.8 |
| MongoDB | 7.0 or newer | 7.0, 9.0, a free Atlas cluster with 8.0 |
| Cassandra | 4.1 or newer | 4.1, 5.0 |
| ScyllaDB | 2025.1 or newer | 2025.1, 2026.4 |
| Vertica | 25.3 or newer | 25.3 |
| Redis | 7.2 or newer | 7.2, 8.12 |
| SQLite | SQLite 3 files | The SQLite version built into Rilo |

Older servers may work but are not tested.

[Usage guide](skills/rilo/SKILL.md) · [Build from source](CONTRIBUTING.md#build-and-run) · [Security](SECURITY.md)

![Rilo in its light and dark themes, split diagonally, with the tables and views of the public schema, a five-line inventory query, and its ten matching rows](docs/images/workspace.png)

## Install on Windows

Download the `windows-x64-setup.exe` file from the [latest release](https://github.com/OutOfStack/rilo/releases/latest) and run it. It installs Rilo in `C:\Program Files\Rilo` and needs administrator rights. The installer is not signed yet, so Windows may show a SmartScreen warning. It downloads Microsoft's WebView2 runtime if Windows does not have it.

Uninstall Rilo from Windows Settings. Saved connections, settings, and SQL drafts stay in `%LOCALAPPDATA%\Rilo`.

For macOS, [build from source](CONTRIBUTING.md#build-and-run).

## Which query produced these rows?

Click **L1–5** beside **Results** in the example above to select the five lines that produced the grid. If you’ve edited the query since running it, **Earlier SQL** shows the original text and leaves your edits intact.

Drag the divider between **Databases** and **Objects** to give either list more room. Drag the divider above **Results** to resize the grid. Focus either divider and use the up and down arrow keys, or double-click it to restore the default split. The arrow at the end of the **Results** bar hides the grid and brings it back. It also comes back when a run fails.

- **Type less.** The editor suggests keywords, schemas, tables, views, and columns as you type.
- **Run just the selection.** Highlight SQL and press `Ctrl+Enter` on Windows or `⌘ Return` on macOS. With nothing selected, Rilo marks and runs the statement at the cursor. **Script…** beside **Run** previews the whole script, the actual server or file, the environment if set, and whether writes are enabled.
- **Find an object.** Press `Ctrl+P` or `⌘ P` to search by name. Tables, views (**V**), and materialized views (**MV**) appear together under each schema. Double-click to preview up to 50 rows.
- **See functions, sequences, and types.** On PostgreSQL and Vertica, functions and sequences are grouped under each schema, and on PostgreSQL also types. Double-click one to read its definition.
- **Inspect or change data.** Open **…** on a table to see columns, constraints, indexes, and triggers, generate DDL or DML drafts, or import CSV. Each query tab has its own database session. **Activity** shows the sessions visible to your user on PostgreSQL and Vertica, the running queries on ClickHouse and MongoDB, and the connected clients on Cassandra, ScyllaDB, and Redis.
- **Look around the server.** **Database info** lists roles and extensions on PostgreSQL, users, roles, grants, custom functions, disks, and cluster nodes on ClickHouse, users and roles on MongoDB, keyspaces, nodes, roles, and permissions on Cassandra and ScyllaDB, nodes, users, roles, grants, and resource pools on Vertica, databases, users, and modules on Redis, and file details on SQLite. It changes nothing.
- **Copy from the results.** Right-click a cell to copy its value, or its row as CSV, JSON Lines, or `INSERT`. Click row numbers to select several rows, then open **Copy 2 rows** (the count follows your selection) to choose a format. From a focused cell, press `Shift+Space` to toggle its row and `Shift+Up` or `Shift+Down` to extend the selection. Select all displayed rows with `Ctrl+A` (`⌘ A` on macOS) or the pinned `#` button. Press `Escape` to clear the selection. Switching tabs or statement results keeps your selection and scroll position. Tab back into the grid to resume at the same cell. Double-click a cell to see a long value whole, with JSON spread over lines. If the clipboard is busy, **Retry copy** repeats the same selection and format.
- **Keep your queries.** Double-click a tab to rename it. Closing a tab keeps its SQL. The clock beside **+** lists closed tabs, so you can find, reopen, or delete them.
- **Export the rows you see.** **Export displayed** includes unselected rows. The footer confirms the count and filename after the save succeeds. **Row limit** applies to the next run or page in any tab. The default is 500 and the range is 1–10,000. A run keeps at most 20 MiB. If there were more rows, the arrows beside the row count show the next ones, and **Export all rows** writes every row to the file. Both run the query again, as the **Reruns query** label beside the arrows reminds you. If paging fails, the Results bar shows the error and the prior page stays in place.

## Connections

Rilo starts disconnected. **Databases** lists saved connections across hosts above the object tree. Click **+** to add one, or choose an entry to connect. The highlight follows the selected tab. Drag entries to reorder them, or right-click one to disconnect, edit, duplicate, or delete it. Hover over a name or focus it with the keyboard to see the full target. **PG** marks PostgreSQL, **CH** ClickHouse, **MO** MongoDB, **CA** Cassandra, **SC** ScyllaDB, **VE** Vertica, **RE** Redis, and **SL** SQLite. A filled badge is connected and an outlined one is not.

Once you’ve saved a profile, the top-left arrow or the search button beside **Databases** opens **Connections**. Search by name, database, or host. Matching aliases come first. A folder match shows the full file path. Use the up and down arrows to move between matches and Enter to open one. Server profiles show the host and port. Focus a profile to see its full target. Escape from Edit returns to the same place in the list. Use **Disconnect…** beside a live database to review the target before disconnecting. Each tab keeps its SQL, results, and transaction on its own database, and shows the engine and the environment, or the host if none is set. The lock marks read-only profiles and the pencil marks profiles that allow writes. Disconnecting leaves your tabs editable.

Rilo follows the light or dark theme of your system. Choose one yourself under **Settings → Theme**.

By default, Rilo disconnects a database after 30 minutes without database activity. Set `idle_timeout_minutes` in **Edit advanced file** to change this or use `0` to disable it. In **Settings**, you can also turn on **Disconnect the previous database when connecting to another**. Existing connections stay open while queries or transactions are in progress.

For a server, enter the host, port, database, and username. On Cassandra and ScyllaDB, the database is a keyspace. On Redis, it is a number, such as `0` or `db0`. ClickHouse uses its HTTP port, usually 8443 with TLS or 8123 without. A MongoDB, Cassandra, or ScyllaDB server without access control needs no username. On Redis, a password without a username signs in as the user `default`. For SQLite, choose an existing database file. It needs no password. Encrypted files are not supported. **Alias** and **Environment** are optional. A blank alias follows the connection details, for example `Test · inventory @ db.example.com` or `inventory @ db.example.com`. Use **Test connection** before **Save & connect**.

**Use TLS** is on by default to encrypt traffic and verify the server. You can turn it off for any host or environment. This leaves traffic unencrypted. Changing TLS requires re-entering any remembered password.

**Read-only mode** is on by default. Choosing **Prod** turns it on again, and you can turn it off for any connection. It blocks writes and imports. Use a restricted database role to enforce permissions.

Switching engines in **New connection** keeps each engine’s endpoint fields until you close the dialog. Re-enter the password after switching. **Cancel** or `Escape` interrupts a pending connection attempt. If **Save & connect** saved the profile before the connection failed, **Retry connection** uses that saved profile.

Saved passwords go in the operating system’s credential vault. **Edit advanced file** opens a per-connection TOML file for timeouts, custom certificates for servers, PostgreSQL search paths, the MongoDB authentication database and replica set, the consistency level of Cassandra and ScyllaDB, and the keys to list on Redis.

ClickHouse has no transactions in Rilo. Every statement is final, and a CSV import that fails can leave the rows of earlier batches.

## MongoDB

Write database commands instead of SQL, for example `{ find: "items", filter: { size: { $gt: 5 } } }`. Shell methods such as `db.items.find()` do not work. Keys can go without quotes, and results are documents in Extended JSON. The editor suggests commands, operators, collections, and fields. Field names come from a sample of 20 documents per collection. Only the names leave the server.

Every write is final. Exports are JSON Lines only, and importing CSV is not available.

For MongoDB Atlas, enter the host name from its connection string and set `srv = true` in **Edit advanced file**. On a free cluster, **Activity** shows only your own operations.

## Cassandra and ScyllaDB

Write CQL. The editor suggests keyspaces, tables, and columns, and quotes the names that need it. `BEGIN BATCH … APPLY BATCH` runs as one statement. Rilo connects only to the node you enter, with the consistency level `LOCAL_QUORUM` unless you change it in **Edit advanced file**.

Every statement is final. **Cancel** stops waiting, but the server may still apply a write. A CSV import replaces the values of rows with the same key, and one that fails can leave some rows.

## Vertica

The editor suggests schemas, tables, and columns, and quotes the names that need it. **Details** shows projections in place of indexes. `COPY` can read files on the server, but not files on your computer. Use **Import CSV** for those.

Statements outside a transaction are saved at once. Inside one, `CREATE`, `ALTER`, `DROP`, and `TRUNCATE` save everything before them, even if they fail.

## Redis

Write one command per line, as in `redis-cli`. A text in quotes can span lines, and a line that starts with `#` is a comment. The editor suggests commands, keys, and the fields of hashes.

**Objects** lists up to 10,000 keys with their types, grouped by the text before the first colon. To choose which keys, set `key_pattern` in **Edit advanced file**. Double-click a key to see its value, or up to 50 parts of a larger one. Rilo reads key names, types, and field names for the list, but no values.

`MULTI` shows **Commit** and **Rollback**, which send `EXEC` and `DISCARD`. Outside it, every command is final. **Read-only mode** allows only commands that read, and no scripts. **Cancel** stops waiting, but the server may still apply a write. Importing CSV is not available.

Rilo connects only to the node you enter. In a cluster, it shows and reads only the keys of that node.

## SQL autosave

Rilo saves changed tabs as plain `.sql` files every three minutes and before quitting. Restarting restores the SQL offline. Click **Reconnect** to run it. Results and sessions stay in memory only. If the final save fails, Rilo asks before quitting without it. Opening Rilo again brings the existing window forward.

Choose **Settings → Choose folder…** to change where drafts are saved. Open and closed tabs are copied to the new folder. Previous files stay in place.

Closing a tab moves its file to the `closed` folder inside it, unless the tab is empty or still has only text that Rilo wrote. Rilo offers the closed tabs when you open a database that has no open ones. It keeps them until you delete them, also after you delete the connection. Any secrets you type into SQL are saved too, so choose a private location.

## Help that works offline

**Show usage guide** reveals the [Markdown guide](skills/rilo/SKILL.md) bundled with Rilo. Read it yourself or share it with an assistant. It contains no credentials, queries, or results and grants no database access.

## Updates

**About** shows the version of Rilo. **Check for updates** there asks GitHub for the latest release and offers its download page if it is newer. Rilo checks only when you click it and never downloads or installs anything itself. Your connections and settings stay when you run a newer installer.

## License

Rilo is available under the [MIT License](LICENSE). Each package includes the licenses of its dependencies in `THIRD-PARTY-NOTICES.txt`.
