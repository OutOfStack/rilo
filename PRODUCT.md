# Product

## Platform

Windows and macOS desktop app built with Wails.

## Users

Rilo serves developers who need to check data while building or debugging software. They may have several databases open at once and switch between them to investigate the same problem.

## Product Purpose

Let a developer find an object, run a query, and inspect the result in one compact window. Before running anything, they should be able to tell which database will receive the query, which text will run, and whether writes are enabled.

## Positioning

Each query tab keeps its own database session, editor text, and results. Switching tabs brings the connection context with it. After an edit, **Earlier SQL** shows the text that produced the displayed rows without replacing the current draft.

## Operating Context

Rilo runs on Windows and macOS in a Wails desktop window. The system webview renders the TypeScript workspace and CodeMirror editor. The window opens at 1280 × 840 and can shrink to 820 × 620.

Developers can find an object with Ctrl+P or ⌘ P, preview its data, then run a selection or the statement at the cursor with Ctrl+Enter or ⌘ Return. Running a whole script is a separate action with a preview.

## Capabilities and Constraints

- PostgreSQL, ClickHouse, Vertica, and SQLite use SQL. Cassandra and ScyllaDB use CQL. MongoDB accepts database commands and Redis accepts command lines. Transaction, cancellation, import, and export behavior varies by engine.
- Rilo starts disconnected. Drafts reopen offline as plain-text files and may contain secrets typed into queries. Results and sessions stay in memory. Saved passwords belong in the operating system’s credential vault.
- Read-only mode defaults to on. Choosing **Prod** turns it back on. Users can enable writes. Database permissions enforce access. Server connections default to verified TLS.
- Paging and exporting all rows run the original query again. The data may have changed since the displayed result was produced.

## Product Principles

1. **Keep the target visible.** Show the active database, environment when set, and write status as the developer moves between tabs.
2. **Keep related work together.** Let developers move between objects, query text, and results without losing their place or reconnecting just to switch tabs.
3. **Make execution deliberate.** Show what will run. Distinguish a confirmed failure from an unknown outcome when a server may still apply a write.
4. **Keep results traceable.** Preserve the link to the executed text even after edits. Make it clear when an action will rerun a query.

## Accessibility & Inclusion

Preserve keyboard access to object search, query execution, result cells, and pane resizing. Keep connection and write status readable as text in both light and dark themes.

## Evidence on Hand

- [README](README.md) describes the workspace and supported engines.
- [Bundled usage guide](skills/rilo/SKILL.md) records shortcuts, safety defaults, and engine-specific limits.
- [UI tests](frontend/e2e/rilo.spec.ts) exercise desktop workflows.
- [Rilo logo](build/logo.svg) is the source for the application icons.
