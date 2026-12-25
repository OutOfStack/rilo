---
name: rilo
description: Help users navigate Rilo, a desktop database client. Use when someone asks how to connect, browse objects, run selected queries, or transfer data in Rilo.
---

# Rilo desktop database client

This version supports **PostgreSQL** only. If asked about another engine, explain that it is unavailable in this version.

**Show usage guide** reveals this Markdown file in the installed application. Use the visible labels for instructions. This guide has no access to the user's database, credentials, editor or screen. Never ask for a password, full connection string or confidential rows.

## Connections

- Open the connection picker. Choose New connection or edit a disconnected profile. Enter the alias, environment, host, port, database and username. Use Test connection before saving. Save stores profile metadata locally. Remember uses the OS vault. Use Edit advanced file for TOML timeouts, ca_file and the PostgreSQL search path. Reconnect for file changes to take effect.
- TLS verifies the host and certificate. Plaintext is available only for Local with a loopback IP such as 127.0.0.1. Prod requires the write guard. Use a restricted database role for real access control.

## PostgreSQL workspace

- Ctrl+P on Windows or Cmd+P on macOS finds schema.name. Select an object and open … for Details, Generate SQL, Copy schema or Import CSV. V marks a view, MV a materialized view. Enter or double-click previews rows in a new tab.
- Check the target. Highlight the exact SQL including predicates. Press Ctrl+Enter or Cmd+Return. Without a selection the highlighted statement at the caret runs. Select explicitly if boundaries are unclear. The arrow beside Run previews a whole script. Guarded connections accept one read statement at a time.
- Each query tab has its own PostgreSQL session. Finish an explicit transaction using COMMIT or ROLLBACK in that tab. Cancel requests interruption. For an unknown outcome, check the server before retrying.
- The line link in Results returns to the executed range. Earlier SQL shows the original without replacing edits. Use the result selector for multiple statements. A failed batch may have rolled back earlier statements.
- Previews retain at most 500 rows or 5 MiB across a run. Export saves the selected result's loaded rows. CSV neutralizes formula prefixes and flattens NULL to empty. JSON Lines keeps NULL distinct and exports other values as text.
- Import CSV appends to a writable table in a separate transaction. Use UTF-8 with exact column names in the first row. Empty fields import as empty strings. Review the target and first row before confirming. Activity shows visible client sessions for the current database.
