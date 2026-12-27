---
name: rilo
description: Help users navigate Rilo, a desktop database client. Use when someone asks how to connect, browse objects, run selected queries, or transfer data in Rilo.
---

# Rilo desktop database client

This version supports **PostgreSQL** servers and **SQLite** files. If asked about another engine, explain that it is unavailable in this version.

**Show usage guide** reveals this Markdown file in the installed application. Use the visible labels for instructions. This guide has no access to the user's database, credentials, editor or screen. Never ask for a password, full connection string or confidential rows.

## Connections

- Rilo starts disconnected. Databases above Objects lists saved connections across hosts. Choose a row to connect, or click + to create a connection. The highlighted row is active. The top-left button opens connection controls.
- PG identifies PostgreSQL and SL identifies SQLite. A filled blue badge means connected and an outlined badge means disconnected. Switch tabs or select a connected row to return to its last tab. When tabs do not fit, the arrow at the end of the tab row lists the hidden ones. Each tab keeps its own target, SQL, results and transaction. Click the selected row and choose Disconnect to close that database’s sessions while keeping tabs editable. Use Reconnect to resume.
- Settings → Theme is System, Light or Dark. System follows the operating system. A choice applies on Save settings, but the window border and window menu change after a restart.
- Settings → Manage connections opens the profile list. Disconnect before editing a connected profile. Settings → Disconnect the previous database when connecting to another is off by default. When enabled it applies only on a new connection, after the new database is reachable. Finish running queries and transactions before disconnecting.
- Idle sessions for a profile close together after 30 minutes without database activity. Active requests and transactions prevent this. Edit advanced file → idle_timeout_minutes accepts 0 to 1440 minutes. Use 0 to keep connections open. Reconnect to apply.
- Choose the engine in New connection. It cannot be changed after saving. For PostgreSQL enter the host, port, database and username. For SQLite see below. Alias and Environment are optional. A blank alias follows the database and host, prefixed with the environment if set, for example Test · inventory @ db.example.com. Use Test connection before saving. Save stores profile metadata locally. Remember uses the OS vault. A new password typed when connecting replaces the remembered one after it works. Use Edit advanced file for TOML timeouts, ca_file and the PostgreSQL search path. Reconnect for file changes to take effect.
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

## Workspace

- Ctrl+P on Windows or Cmd+P on macOS finds schema.name. Select an object and open … for Details, Generate SQL, Copy schema or Import CSV. V marks a view, MV a materialized view. Enter or double-click previews rows in a new tab.
- The editor suggests keywords, schemas, tables, views and columns while you type. Enter inserts the highlighted one, Escape closes the list and Ctrl+Space opens it. Tables outside the default schema are inserted as schema.name. Type a schema and a dot to see only its tables, or a table or its alias and a dot to see only its columns. Without a dot, columns come from the tables named in the same statement, so write FROM first. The object list and suggestions reload after CREATE, ALTER or DROP runs, or after its transaction commits. Click Refresh objects for changes made by a function or another program.
- Check the target. Highlight the exact SQL including predicates. Press Ctrl+Enter or Cmd+Return. Without a selection the highlighted statement at the caret runs. Select explicitly if boundaries are unclear. The arrow beside Run previews a whole script. In read-only mode PostgreSQL runs each statement of a script in its own read-only transaction. The run stops at the first error or blocked write.
- Rilo opens a metadata session when you connect. Each query tab opens its own database session on first execution. Finish an explicit transaction using COMMIT or ROLLBACK in that tab. Cancel requests interruption. For an unknown outcome, check the database before retrying.
- Drag the divider above Results or focus it and use the up and down arrow keys to resize the grid. Double-click the divider to reset it.
- The line link in Results returns to the executed range. Earlier SQL shows the original without replacing edits. Use the result selector for multiple statements. A failed batch may have rolled back earlier statements.
- Row limit beside Export sets how many rows each result keeps, 500 by default and up to 10,000. It applies from the next run in any tab and returns to 500 after a restart. A run keeps at most 20 MiB in total. Preview limited means there were more rows. The time beside the row count is how long the run took. Export saves the selected result's loaded rows. CSV neutralizes formula prefixes and flattens NULL to empty. JSON Lines keeps NULL distinct and exports other values as text.
- Import CSV appends to a writable table in a separate transaction. Use UTF-8 with exact column names in the first row. Empty fields import as empty strings. Review the target and first row before confirming. Activity shows visible client sessions for the current PostgreSQL database as they were when it opened. connected is the age of the session and in state is the time since its state last changed. The session that loads the list is always active for 0 seconds. Use Refresh to update the list.
