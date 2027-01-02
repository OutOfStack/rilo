# Contributing to Rilo

[Rilo](README.md) uses Go and Wails for the desktop app and TypeScript with CodeMirror 6 for the editor. The system webview renders the workspace.

## Build and run

Use GNU Make, Go 1.27, and Node.js 22.18+ with npm. Install WebView2 on Windows or the Xcode command line tools on macOS. Make runs the Wails CLI in the version that `go.mod` names, so it needs no installation. Run from the repository root.

```sh
make run
```

Run each command on the target OS. The short commands detect the host and use its native architecture.

| Action | Current OS | Windows | macOS |
| --- | --- | --- | --- |
| Build | `make build` | `make build-windows` | `make build-macos` |
| Launch the existing build | `make launch` | `make launch-windows` | `make launch-macos` |
| Build and launch | `make run` | `make run-windows` | `make run-macos` |

The Windows executable is `build/bin/Rilo.exe`. The macOS bundle is `build/bin/Rilo.app`.

Run `make dev` for local development. It reloads the frontend and rebuilds the backend when files change.

All builds share your saved connections and drafts. Run `make launch-clean` to start the existing build with an empty temporary data folder, or set `RILO_DATA_DIR` to choose one. See [Clean sessions](.agents/skills/ui-tests/SKILL.md#clean-sessions).

The build generates Wails bindings and embeds the compiled frontend in the executable. It also copies [the usage guide](skills/rilo/SKILL.md) into the package. The Windows executable needs its adjacent `skills` directory. On macOS the guide lives under `Contents/Resources/skills/rilo` in the app bundle.

The package also includes [the license](LICENSE) and `THIRD-PARTY-NOTICES.txt` with the licenses of the Go and npm dependencies. [notices.ts](build/notices.ts) writes the notices during the build, and fails if a new dependency has no license file.

## Release

Publish a GitHub release with a tag such as `v0.1.0`. The [release workflow](.github/workflows/release.yml) builds that tag and attaches `Rilo-0.1.0-windows-x64-setup.exe` to the release. The installer is not signed.

To build it locally, install [Inno Setup 6](https://jrsoftware.org/isinfo.php) and run `make installer VERSION=0.1.0`. The result is in `build/bin`. The installer puts Rilo in `C:\Program Files\Rilo`. Uninstalling keeps connections, settings and drafts.

`VERSION` goes into the installer, the file properties and the program, which shows it in **About** and compares it with the latest release. The release workflow takes it from the tag. Without it the version is `0.0.0`, and **About** shows a development build.

## Project layout

- [main.go](main.go) embeds the frontend and wires the application into Wails.
- [internal/app](internal/app) owns the Wails methods, query sessions, native dialogs, and file transfers.
- [internal/engine](internal/engine/engine.go) defines the session interface and result types. [postgres](internal/engine/postgres), [clickhouse](internal/engine/clickhouse), [mongodb](internal/engine/mongodb), [cassandra](internal/engine/cassandra), [vertica](internal/engine/vertica), [redis](internal/engine/redis) and [sqlite](internal/engine/sqlite) implement connections, execution, catalog queries, and CSV appends. SQLite runs as WebAssembly compiled to Go, so it needs no C compiler. ClickHouse uses the official [clickhouse-go](https://github.com/ClickHouse/clickhouse-go) driver over HTTP. MongoDB uses the official [mongo-go-driver](https://github.com/mongodb/mongo-go-driver). Cassandra and ScyllaDB share the official [cassandra-gocql-driver](https://github.com/apache/cassandra-gocql-driver). Vertica uses only the message package of the official [vertica-sql-go](https://github.com/vertica/vertica-sql-go), because the driver itself rounds `NUMERIC` values and reads whole results into memory. Redis has its own small RESP3 client, because [go-redis](https://github.com/redis/go-redis) loses the order of map replies, reads whole replies into memory and does not stop a blocked read on cancel.
- [internal/profiles](internal/profiles) validates connection settings and manages credentials.
- [frontend/src](frontend/src) contains the connection form, object browser, editor, and results grid. The build regenerates `frontend/bindings`. The logo is [logo.svg](build/logo.svg). After changing it, render `build/appicon.png` and `build/windows/icon.ico` again.

To add a database engine, follow [its checklist](.agents/skills/add-engine/SKILL.md).

## Lint and test

Run `make test` to run both suites without building the desktop app. `make test-go` runs the Go tests under `internal/` and `make test-ts` runs the frontend tests with Node.js. The integration tests for database servers are opt-in. The SQLite tests use temporary files and always run.

Before linting a clean checkout, run `make build` to install frontend dependencies and generate the embedded assets and Wails bindings.

Run `make lint` to check both languages. Use `make lint-go` for golangci-lint or `make lint-ts` for Oxlint and TypeScript type checking. Oxlint checks the frontend source and tests, leaving generated Wails files alone.

```sh
make test
make lint
```

[CI](.github/workflows/ci.yml) builds, tests, lints, and installs Rilo on Windows for pull requests and pushes to `main`. It skips the integration tests for database servers and the UI tests.

On Windows, `make test-ui` runs the [UI tests](.agents/skills/ui-tests/SKILL.md) with Playwright against disposable PostgreSQL, ClickHouse, MongoDB, Cassandra, Vertica and Redis containers. That page also lists the cases to check by hand.

The [integration test](internal/app/integration_test.go) runs only with `RILO_TEST_PORT` set. Point it at a disposable, password-authenticated, non-TLS PostgreSQL instance listening on loopback. Set `RILO_TEST_PASSWORD` for the `postgres` user and database. Run `go test -count=1 -run Postgres ./internal/app`. The test creates and drops a unique schema and exercises DDL, transactions, cancellation, imports, result precision and guarded reads.

The [ClickHouse test](internal/app/clickhouse_test.go) runs only with `RILO_TEST_CLICKHOUSE_PORT` set to the HTTP port of a disposable server without TLS on loopback. Set `RILO_TEST_CLICKHOUSE_PASSWORD` for the `default` user, which needs access management. Run `go test -count=1 -run ClickHouse ./internal/app`. It creates and drops its own database and user.

```sh
podman run -d --rm --name rilo-clickhouse -p 58123:8123 -e CLICKHOUSE_PASSWORD=rilo-disposable -e CLICKHOUSE_DEFAULT_ACCESS_MANAGEMENT=1 docker.io/clickhouse/clickhouse-server:26.8-alpine
```

The [MongoDB test](internal/app/mongodb_test.go) runs only with `RILO_TEST_MONGODB_PORT` set to the port of a disposable server without TLS on loopback. Set `RILO_TEST_MONGODB_PASSWORD` for the `root` user. Run `go test -count=1 -run MongoDB ./internal/app`. It creates and drops its own databases and user.

```sh
podman run -d --rm --name rilo-mongodb -p 57017:27017 -e MONGO_INITDB_ROOT_USERNAME=root -e MONGO_INITDB_ROOT_PASSWORD=rilo-disposable docker.io/library/mongo:9.0
```

The [Cassandra test](internal/app/cassandra_test.go) runs on Cassandra with `RILO_TEST_CASSANDRA_PORT` and on ScyllaDB with `RILO_TEST_SCYLLADB_PORT`, each the port of a disposable server without TLS on loopback. Set `RILO_TEST_CASSANDRA_PASSWORD` and `RILO_TEST_SCYLLADB_PASSWORD` for the superuser `cassandra`. Cassandra needs materialized views turned on. Run `go test -count=1 -run Cassandra ./internal/app`. It creates and drops its own keyspaces and roles.

```sh
podman run -d --rm --name rilo-cassandra -p 59042:9042 -e MAX_HEAP_SIZE=512M -e HEAP_NEWSIZE=128M docker.io/library/cassandra:5.0 sh -c "sed -i 's/AllowAllAuthenticator/PasswordAuthenticator/; s/AllowAllAuthorizer/CassandraAuthorizer/; s/^materialized_views_enabled: false/materialized_views_enabled: true/' /etc/cassandra/cassandra.yaml && exec docker-entrypoint.sh cassandra -f"
podman run -d --rm --name rilo-scylladb -p 59043:9042 docker.io/scylladb/scylla:2025.1 --smp 1 --memory 750M --overprovisioned 1 --developer-mode 1 --authenticator PasswordAuthenticator --authorizer CassandraAuthorizer
```

Both start with the password `cassandra` after about a minute. ScyllaDB 2026.4 has no default user. Add `--auth-superuser-name` and `--auth-superuser-salted-password`.

If the Activity test times out on Cassandra, the container cannot look up the name of your address. Add `--add-host client:<address>` with the address that the server sees.

The [Vertica test](internal/app/vertica_test.go) runs only with `RILO_TEST_VERTICA_PORT` set to the port of a disposable server without TLS on loopback. It needs a database named `rilo`. Set `RILO_TEST_VERTICA_PASSWORD` for the user `dbadmin`. Run `go test -count=1 -parallel 3 -run Vertica ./internal/app`. It creates and drops its own schemas and user, and turns TLS on and off. The `vertica` image in [app.ts](frontend/e2e/app.ts) shows how to start one. Its use is subject to the license of Vertica Community Edition.

The [Redis test](internal/app/redis_test.go) runs only with `RILO_TEST_REDIS_PORT` set to the port of a disposable server without TLS on loopback. Set `RILO_TEST_REDIS_PASSWORD` for the user `default`. Run `go test -count=1 -run Redis ./internal/app ./internal/engine/redis`. It empties the databases 1 to 9 and creates and drops its own user.

```sh
podman run -d --rm --name rilo-redis -p 56379:6379 docker.io/library/redis:8-alpine redis-server --requirepass rilo-disposable
```

## Checking desktop changes

- Test connection changes with a disposable profile. Check that a failed database switch preserves the original workspace and a successful switch refreshes the tree. TLS defaults to on and can be turned off for any host. Profile metadata lives in `%LOCALAPPDATA%\Rilo\profiles` on Windows and `~/Library/Application Support/Rilo/profiles` on macOS. Deleting a profile retains its hand-edited TOML.
- Check that selecting SQL runs exactly that text. Edit the query after running it and verify that **Earlier SQL** displays the original. Switch between two connected databases and verify that each tab retains its backend PID, SQL and results. Disconnecting preserves tabs. Restarting restores only the SQL from the configured autosave folder, without connecting.
- Each connected profile has one metadata connection and up to eight query sessions on demand. Check manual disconnect, idle expiry and optional disconnect on a new connection with an open transaction. A run can display up to 100 result sets. How engines limit and page rows is in [the add-engine skill](.agents/skills/add-engine/SKILL.md#row-limit-pages-and-export). What that means for each database is in [the usage guide](skills/rilo/SKILL.md).
- For transfers, check empty strings and SQL NULL. CSV export flattens NULL to empty and escapes formula prefixes. JSON Lines preserves NULL and writes other values as text. **Export all rows** must stream a result of any size without keeping it in memory, and a failed or cancelled one must leave an existing file intact. CSV import appends text values in a separate transaction, or in batches on ClickHouse.
- Review generated SQL as a draft. Table DDL omits standalone indexes, permissions, and storage settings.

## Maintaining the bundled skill

Rilo ships [skills/rilo/SKILL.md](skills/rilo/SKILL.md) as its offline usage guide. Update it in the same change as any user-facing feature that affects the instructions. Check the names of controls, shortcuts, safety defaults, and limits against the app.

When adding or removing database support, update the supported engines in both the skill and [README.md](README.md). Describe engine-specific workflows and limitations as they work in the current build. Keep planned features out of the guide.

After packaging, verify that **Show usage guide** reveals the updated file.
