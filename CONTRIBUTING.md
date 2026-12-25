# Contributing to Rilo

[Rilo](README.md) uses Go and Wails for the desktop app and TypeScript with CodeMirror 6 for the editor. The system webview renders the workspace.

## Build and run

Use GNU Make, Go 1.27, Node.js 22.18+ with npm, and Wails 2.17.4. Install WebView2 on Windows or the Xcode command line tools on macOS. Run from the repository root with Go's binary directory on PATH.

```sh
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.4
wails doctor
make run
```

Run each command on the target OS. The short commands detect the host and use its native architecture.

| Action | Current OS | Windows | macOS |
| --- | --- | --- | --- |
| Build | `make build` | `make build-windows` | `make build-macos` |
| Launch the existing build | `make launch` | `make launch-windows` | `make launch-macos` |
| Build and launch | `make run` | `make run-windows` | `make run-macos` |

The Windows executable is `build/bin/Rilo.exe`. The macOS bundle is `build/bin/Rilo.app`. Make uses the Wails CLI in `build/tools` if present, then falls back to `wails` on PATH.

Run `make dev` for local development. Use a disposable database for development since Wails exposes the development bridge locally.

The build generates Wails bindings and embeds the compiled frontend in the executable. It also copies [the usage guide](skills/rilo/SKILL.md) into the package. Distribute the Windows executable with its adjacent `skills` directory. On macOS the guide lives under `Contents/Resources/skills/rilo` in the app bundle.

## Project layout

- [main.go](main.go) embeds the frontend and wires the application into Wails.
- [internal/app](internal/app) owns the Wails methods, query sessions, native dialogs, and file transfers.
- [internal/engine/postgres](internal/engine/postgres) handles PostgreSQL connections, execution, and catalog queries.
- [internal/profiles](internal/profiles) validates connection settings and manages credentials.
- [frontend/src](frontend/src) contains the connection form, object browser, editor, and results grid. Wails regenerates `frontend/wailsjs` during the build.

## Tests

Run `make build` first on a clean checkout to create the embedded frontend and bindings.

```sh
go vet ./...
go test ./...
npm --prefix frontend test
```

The [integration test](internal/app/integration_test.go) runs only with `RILO_TEST_PORT` set. Point it at a disposable, password-authenticated, non-TLS PostgreSQL instance listening on loopback. Set `RILO_TEST_PASSWORD` for the `postgres` user and database. Run `go test -count=1 -run TestPostgres ./internal/app`. The test creates and drops a unique schema and exercises DDL, transactions, cancellation, imports, result precision and guarded reads.

## Checking desktop changes

- Test connection changes with a disposable profile. Only **Local** permits disabling TLS, and the host must be a literal loopback IP such as `127.0.0.1`. Profile metadata lives in `%LOCALAPPDATA%\Rilo\profiles` on Windows and `~/Library/Application Support/Rilo/profiles` on macOS. Deleting a profile retains its hand-edited TOML.
- Check that selecting SQL runs exactly that text. Edit the query after running it and verify that **Earlier SQL** displays the original. Tabs and results live in memory and disappear on disconnect.
- Rilo opens one metadata connection and up to eight query sessions on demand. A run can display up to 100 result sets. Preview limits cap retained data, but PostgreSQL can still process and transmit additional rows.
- For transfers, check empty strings and SQL NULL. CSV export flattens NULL to empty and escapes formula prefixes. JSON Lines preserves NULL and writes other values as text. CSV import appends text values in a separate transaction.
- Review generated SQL as a draft. Table DDL omits standalone indexes, permissions, and storage settings.

## Maintaining the bundled skill

Rilo ships [skills/rilo/SKILL.md](skills/rilo/SKILL.md) as its offline usage guide. Update it in the same change as any user-facing feature that affects the instructions. Check the names of controls, shortcuts, safety defaults, and limits against the app.

When adding or removing database support, update the supported engines in both the skill and [README.md](README.md). Describe engine-specific workflows and limitations as they work in the current build. Keep planned features out of the guide.

After packaging, verify that **Show usage guide** reveals the updated file.
