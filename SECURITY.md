# Security

## Report a vulnerability

Report it privately through [GitHub](https://github.com/OutOfStack/rilo/security/advisories/new), not in a public issue. Say which version you use and how to reproduce the problem. Leave out passwords and real data.

Fixes go into the next release. Older versions get no updates.

## What Rilo protects

- **Passwords.** Remembered passwords are kept in the operating system's credential vault. Rilo asks again if the host, port, database, username, environment, TLS setting or CA certificate of a connection changes.
- **Connections.** New server connections use TLS 1.2 or newer and verify the server. Turning off **Use TLS** leaves traffic unencrypted.
- **Exports.** CSV copies and exports escape text that a spreadsheet would run as a formula.
- **Updates.** Rilo contacts GitHub only when you click **Check for updates**, and never downloads or installs anything itself.

## What it does not protect

- **Read-only mode prevents mistakes. It does not enforce permissions.** Anyone using Rilo can turn it off. On PostgreSQL, a query can also call a function whose effect no rollback undoes, such as `pg_terminate_backend`. On Vertica, functions such as `CLOSE_SESSION` and `EXPORT_OBJECTS` can still act on the server. With writes enabled, a function that a `SELECT` calls for many rows runs only for about as many as **Row limit** shows. For production, connect as a database user that can only read, or make the SQLite file read-only.
- **SQL drafts are plain text.** They include any secrets you type, and closed tabs stay until you delete them. Changing the autosave folder leaves the old files in place.
- **Interrupted writes can be partly saved.** A failed CSV import can leave some rows on ClickHouse, Cassandra and ScyllaDB. A stopped MongoDB command keeps the changes it already made, and Cassandra, ScyllaDB and Redis may still apply a cancelled write. If the connection drops, check the data before you retry on any database.
- **The Windows installer is not signed.** Download it only from the [releases page](https://github.com/OutOfStack/rilo/releases/latest).
- **Your user account is the boundary.** A program that runs as you can read your drafts and exports, and may be able to read saved passwords.
