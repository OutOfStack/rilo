---
name: rilo
description: Help users navigate Rilo, a desktop database client. Use when someone asks how to connect, browse objects, run selected queries, or transfer data in Rilo.
---

# Rilo desktop database client

This version supports **PostgreSQL**, **ClickHouse** and **MongoDB** servers and **SQLite** files. It supports PostgreSQL 15 or newer, tested with 18, ClickHouse 25.3 or newer, tested with 25.3 and 26.8, and MongoDB 7.0 or newer, tested with 7.0, 9.0 and a free Atlas cluster with 8.0. Older servers may work but are not tested. If asked about another engine, explain that it is unavailable in this version.

**Show usage guide** reveals this Markdown file in the installed application. Use the visible labels for instructions. This guide has no access to the user's database, credentials, editor or screen. Never ask for a password, full connection string or confidential rows.

## Connections

- Rilo starts disconnected. Databases above Objects lists saved connections across hosts. Choose a row to connect, or click + to create a connection. The highlighted row is active. The top-left button opens connection controls.
- PG identifies PostgreSQL, CH ClickHouse, MO MongoDB and SL SQLite. A filled blue badge means connected and an outlined badge means disconnected. Switch tabs or select a connected row to return to its last tab. When tabs do not fit, the arrow at the end of the tab row lists the hidden ones. Each tab keeps its own target, SQL, results and transaction. Click the selected row and choose Disconnect to close that database’s sessions while keeping tabs editable. Use Reconnect to resume.
- Settings → Theme is System, Light or Dark. System follows the operating system. A choice applies on Save settings, but the window border and window menu change after a restart.
- Settings → Manage connections opens the profile list. Disconnect before editing a connected profile. Settings → Disconnect the previous database when connecting to another is off by default. When enabled it applies only on a new connection, after the new database is reachable. Finish running queries and transactions before disconnecting.
- Idle sessions for a profile close together after 30 minutes without database activity. Active requests and transactions prevent this. Edit advanced file → idle_timeout_minutes accepts 0 to 1440 minutes. Use 0 to keep connections open. Reconnect to apply.
- Choose the engine in New connection. It cannot be changed after saving. For PostgreSQL enter the host, port, database and username. For SQLite, ClickHouse and MongoDB see below. Alias and Environment are optional. A blank alias follows the database and host, prefixed with the environment if set, for example Test · inventory @ db.example.com. Use Test connection before saving. Save stores profile metadata locally. Remember uses the OS vault. A new password typed when connecting replaces the remembered one after it works. Use Edit advanced file for TOML timeouts, ca_file and the PostgreSQL search path. Reconnect for file changes to take effect.
- Use TLS starts on and verifies the server certificate and host. Turning it off leaves traffic unencrypted for any host or environment. A change to TLS requires re-entering any remembered password. The advanced ca_file setting applies only when TLS is on.
- Read-only mode starts on, and choosing Prod turns it on again. It can be turned off for any connection. It blocks writes and imports. Use a restricted database role to enforce permissions.

## SQL drafts

- Rilo autosaves changed tabs every three minutes and on normal exit. Startup restores editor text offline without running SQL. Results are kept in memory only. If saving fails on exit, Rilo offers Quit without saving. Only one Rilo window runs at a time. Discard and close removes that tab’s autosave in the current folder.
- Settings → Choose folder… → Save settings copies open drafts and leaves existing files in the old folder. Use a private folder because .sql files contain all SQL text, including any secrets typed into queries.

## SQLite

- Choose SQLite as the engine, then Choose file… or type the full path. There is no host, username, password or TLS. The file must already exist. Rilo does not create databases and cannot open encrypted ones.
- Read-only mode opens the file without write access.
- Each query tab opens the file separately. If another tab or program holds a write lock, Rilo waits up to connect_timeout_seconds and then reports that the database is locked.
- Outside a transaction, statements before a failed one stay applied. Use BEGIN and COMMIT to group them. BLOB values appear as X'…'. Import CSV converts text to the type of each column. Replace parameters such as ? and $1 with values before running.
- Activity is unavailable, because a file has no server sessions. Edit advanced file has only the three timeouts. The [postgres] and ca_file settings do not apply.

## ClickHouse

- Choose ClickHouse as the engine and enter the host, HTTP port, database and username. The port is usually 8443 with TLS and 8123 without. Use TLS switches between these two and keeps any other port. The native ports 9000 and 9440 do not work.
- Objects lists every database of the server as a schema, except the system ones. Queries in a tab start in the database of the connection. V marks a view, MV a materialized view. Details lists the keys and data skipping indexes. Generate SQL → UPDATE writes ALTER TABLE … UPDATE.
- Rilo sends one statement at a time. SET, USE and temporary tables last for the tab. The server forgets them after an hour without queries or after a restart, and Rilo reports it before running anything else.
- There are no transactions, so Commit and Rollback do not appear and every statement is final. Cancel and the time limit also ask the server to stop the query, but changes it already made stay. Behind a load balancer Rilo repeats that request, because it can reach another server. If Rilo reports that ClickHouse did not confirm the stop, the statement may still run. Check the running queries on every server before you repeat a write.
- Read-only mode allows only statements such as SELECT, SHOW, DESCRIBE, EXPLAIN, SET and USE, and the server refuses writes too. It blocks PARALLEL WITH, and a query that contains the word insert cannot change settings.
- Do not add a FORMAT clause. Rilo shows every result as a table. Arrays, maps and tuples appear as ClickHouse text.
- Names are case-sensitive and can stand in double quotes or backticks. Quotes and names use backslash escapes.
- Import CSV adds rows in batches of up to 100,000. If a batch fails, none of its rows are added but earlier batches stay. The error names the data row and how many rows were added. If it says that later rows may have been added too, check the table before importing again. An empty field becomes 0 in an integer or decimal column and is an error for floats and dates.
- Activity shows the queries running on the connected server that your user may see. Edit advanced file has the three timeouts and ca_file.

## MongoDB

- Choose MongoDB as the engine and enter the host, port, database and username. The port is usually 27017. Leave the username empty only if the server has no access control. Rilo checks the password against the database admin. If the user was created in another database, set auth_source in Edit advanced file.
- Rilo connects to the one server you enter. To follow the primary of a replica set, set replica_set in Edit advanced file. For an address that starts with mongodb+srv://, enter only its host name and set srv = true, which ignores the port. Rilo does not accept connection strings.
- Write one database command per statement, such as { find: "items", filter: { size: { $gt: 5 } }, limit: 20 }. Shell methods such as db.items.find() do not work. Keys can go without quotes, and single quotes, comments and trailing commas are allowed. Write special types as Extended JSON, such as { $oid: "…" } or { $date: "2024-01-02T00:00:00Z" }, not ObjectId("…").
- Semicolons between commands are optional. Add $db: "name" to a command to run it on another database.
- Results are documents in Extended JSON. They show 64-bit integers as plain numbers. Row limit counts documents. Export writes JSON Lines, one document per line. CSV export and Import CSV are not available.
- The editor suggests commands, parameters, operators, collections and fields. Fields come from the collections named in the same command, so write find or aggregate first. Rilo learns field names from 20 documents per collection and types in Details from 100. It asks the server for names and types only, not values. A rare field can be missing.
- Objects lists the collections and views of the connected database. Generate command opens a draft. The update and delete drafts match nothing until you replace their filter. The list reloads after commands that create, drop, rename, insert or upsert.
- There are no transactions in Rilo, so every write is final. A write command that fails can keep part of its changes, and the reply below the error counts them. Cancel stops the command on the server but keeps changes it already made. If the server does not confirm that a write stopped, the message says so. Check the data before running it again.
- Read-only mode allows only commands known to read, such as find, aggregate, count, distinct and explain. It refuses aggregate with $out or $merge. Use a database user with the role read to enforce permissions.
- Activity shows the operations running on the connected server. Without the privilege inprog it shows only your own. Free MongoDB Atlas clusters always do.

## Workspace

- Ctrl+P on Windows or Cmd+P on macOS finds schema.name. Select an object and open … for Details, Generate SQL, Copy schema or Import CSV. V marks a view, MV a materialized view. Enter or double-click previews rows in a new tab.
- The editor suggests keywords, schemas, tables, views and columns while you type. Enter inserts the highlighted one, Escape closes the list and Ctrl+Space opens it. Tables outside the default schema are inserted as schema.name. The default schema is the one the connection opened with, also after USE or SET search_path. Type a schema and a dot to see only its tables, or a table or its alias and a dot to see only its columns. Without a dot, columns come from the tables named in the same statement, so write FROM first. The object list and suggestions reload after CREATE, ALTER, DROP or RENAME runs, or after its transaction commits. Click Refresh objects for changes made by a function or another program.
- Check the target. Highlight the exact SQL including predicates. Press Ctrl+Enter or Cmd+Return. Without a selection the highlighted statement at the caret runs. Select explicitly if boundaries are unclear. The arrow beside Run previews a whole script. In read-only mode PostgreSQL runs each statement of a script in its own read-only transaction. The run stops at the first error or blocked write.
- Rilo opens a metadata session when you connect. Each query tab opens its own database session on first execution. Finish an explicit transaction using COMMIT or ROLLBACK in that tab. Cancel requests interruption. For an unknown outcome, check the database before retrying.
- Drag the divider above Results or focus it and use the up and down arrow keys to resize the grid. Double-click the divider to reset it. The arrow at the end of the Results bar hides the grid, so the editor takes its space, and shows it again at the same height. Row count and time stay visible. A run that fails shows the grid again. It is visible after a restart.
- About in the footer shows the version, the licenses and the GitHub page. Check for updates asks GitHub for the latest release only when clicked. If there is a newer one, Open download page opens it in the browser. Rilo does not install updates itself.
- The line link in Results returns to the executed range. Earlier SQL shows the original without replacing edits. Use the result selector for multiple statements. A failed batch may have rolled back earlier statements.
- Row limit beside Export sets how many rows each result keeps, 500 by default and up to 10,000. It applies from the next run in any tab and returns to 500 after a restart. A run keeps at most 20 MiB in total. Preview limited means there were more rows. The time beside the row count is how long the run took. Export saves the selected result's loaded rows. CSV neutralizes formula prefixes and flattens NULL to empty. JSON Lines keeps NULL distinct and exports other values as text.
- Import CSV appends to a writable table in a separate transaction, except in ClickHouse. It is not available for MongoDB. Use UTF-8 with exact column names in the first row. Empty fields import as empty strings. Review the target and first row before confirming. On PostgreSQL, Activity shows visible client sessions for the current database as they were when it opened. connected is the age of the session and in state is the time since its state last changed. The session that loads the list is always active for 0 seconds. Use Refresh to update the list.
