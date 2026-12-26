---
name: ui-tests
description: Run, extend or manually check Rilo's UI tests. Use when a change affects what a user sees or does in Rilo, when asked to test the app end to end, to run a manual test case, or to start Rilo without the user's saved connections.
---

# Rilo UI tests

1. Find the cases below that cover the change. Run them by ID while working.
2. Update or [add cases](#adding-a-case) for new behavior, including its error messages.
3. Run `make test-ui` in full before finishing. It takes about 4 minutes, so run it in the background.
4. Run the [manual cases](#manual-cases) only when asked, or when the change touches a native dialog or the window frame and you can control the desktop. Otherwise report them as not run.

If a case fails, find the cause before changing its expectation. A case that fails only sometimes is still a failure.

Playwright drives the real Go backend and the built frontend against a real PostgreSQL server. The cases below are automated in [rilo.spec.mjs](../../../frontend/e2e/rilo.spec.mjs). Native dialogs are out of Playwright's reach. The test build answers file and folder dialogs with a path from the test, and everything after the dialog is real. A [short list](#manual-cases) for the dialogs themselves is run by hand or by an agent that can control the desktop.

## Run

Windows only. Requires the [build tools](../../../CONTRIBUTING.md#build-and-run) and a database.

```sh
make build     # once, generates the Wails bindings
make test-ui
```

**Database.** With no configuration, the tests start a disposable `postgres:18-alpine` container named `rilo-ui-test` using Podman or Docker, whichever responds first, and remove it afterwards. To use an existing server, set the port and the password of its `postgres` user. It must listen on 127.0.0.1 and accept non-TLS connections with a password. The tests drop and recreate the `rilo_ui` schema, so use a disposable server.

```sh
RILO_TEST_PORT=5432 RILO_TEST_PASSWORD=... make test-ui
```

**Options.** Run one case or watch it from `frontend` after `make test-ui` has built the app:

```sh
npm run test:ui -- -g SQL-03            # by ID
RILO_SHOW_WINDOW=1 npm run test:ui      # show the window
```

The window opens off screen. Screenshots and page snapshots of failures go to `rilo-ui-results` in the system temporary folder.

**How it works.** The tests build Rilo with the `uitest` tag, which opens a DevTools port of its webview on 127.0.0.1. Playwright attaches to that port and drives the app's own window. Release builds leave this code out. Each test gets a new Rilo process and data folder.

## Clean sessions

Every build of Rilo shares the saved connections, settings and drafts in `%LOCALAPPDATA%\Rilo` on Windows or `~/Library/Application Support/Rilo` on macOS. Set `RILO_DATA_DIR` to use another folder. A session with its own folder runs beside the normal window.

```sh
make launch-clean                     # existing build, new empty temporary folder
RILO_DATA_DIR=/path/to/data make run  # keep the data between runs
```

Remembered passwords always go to the operating system's credential vault, under the ID of their connection. Delete a test connection in Rilo to remove its password.

## Automated cases

Each test starts disconnected. Tests that call `seed` start with this data:

| Object | Contents |
| --- | --- |
| `rilo_ui.items` | `(1, 'bolt', NULL)`, `(2, 'nut', '')`, `(3, 'gear', '=1+1')`, index `items_name` |
| `rilo_ui.items_view` | View of `id` and `name` |
| `rilo_ui.items_mv` | Materialized view with the row count |

### Connections

| ID | Steps | Expected |
| --- | --- | --- |
| CON-01 | Launch with no profiles. Click **Add a connection**. | Footer shows **Disconnected** and **Activity** is disabled. Port is 5432, database `postgres`. **Use TLS** and **Read-only mode** are on, **Remember** is off. |
| CON-02 | Toggle **Use TLS**. Set **Environment** to Prod, then Test. | The hint warns only while TLS is off. The alias placeholder follows the environment. Prod checks and locks **Read-only mode**, Test unlocks it. |
| CON-03 | Fill the form. Click **Test connection**, then close. | Shows version, database, user and latency. Nothing is saved or connected. |
| CON-04 | Save & connect with an alias and Prod. Run the starter query. | Header shows alias, **PROD** and **Read-only**. Footer shows version, endpoint and **Unencrypted**. The query returns `postgres`, `postgres`. |
| CON-05 | Connect with a wrong password, a missing database, TLS against a non-TLS server, a closed port. | Each shows its own reason. The form stays usable and Rilo stays disconnected. |
| CON-06 | Save `One`. Duplicate it, try alias `one`, then `Two`. Delete `Two`. | The alias check ignores case. The list shows `One` and `Two`, then only `One`. |
| CON-07 | Connect with **Remember** on. Disconnect and reconnect without typing a password. Turn TLS on and save. | Reconnect works. `profiles.json` contains no password. The TLS change asks for the password again. |
| CON-08 | Run a query, **Disconnect**, then **Reconnect**. | SQL and results stay while **Run** is disabled. Queries work after reconnecting. |
| CON-09 | Run `BEGIN`. Disconnect. Roll back and disconnect. | The first attempt is refused because of the open transaction. The second succeeds. |
| CON-10 | Set `idle_timeout_minutes = 1`, connect and wait. | Rilo disconnects within 100 seconds and offers **Reconnect**. |
| CON-11 | Set `connect_timeout_seconds = 0` and connect. | The error states the allowed range. |
| CON-12 | Connect with **Remember** on. Edit the connection, type a wrong password and **Save & connect**. Reconnect without typing one. | The first attempt fails. The remembered password still works. |
| CON-13 | Run a query, disconnect, change **Database** and save. | The old results are cleared. The SQL stays. |

### TLS

These start a second container, `rilo-ui-test-tls`, that accepts only TLS and uses a new self-signed certificate for 127.0.0.1. They are skipped when `RILO_TEST_PORT` is set.

| ID | Steps | Expected |
| --- | --- | --- |
| TLS-01 | Connect with **Use TLS** off. | The error says the server may require TLS and to turn on **Use TLS**. Rilo stays disconnected. |
| TLS-02 | Connect with **Use TLS** on and no `ca_file`. | Certificate verification fails. Rilo stays disconnected. |
| TLS-03 | Set `ca_file` to the certificate and connect. | The footer shows **TLS verified** and PostgreSQL reports an encrypted session. |
| TLS-04 | Reconnect over TLS with a wrong password. | The error blames the password and does not mention TLS. |

### Queries

| ID | Steps | Expected |
| --- | --- | --- |
| SQL-01 | Select the second of three statements. Press `Ctrl+Enter`. | The button reads **Run selection · L2**. Only that result appears. |
| SQL-02 | Put the cursor in a two-line statement after one containing `';'`. Run. | The button and result link both read L2–3. |
| SQL-03 | Click the arrow beside **Run**, then **Run script**. | The preview shows the whole script. The selector lists both results and switches between them. |
| SQL-04 | Run a query, edit it, click the source link. | The link reads **Earlier SQL** and shows the original. The edit is kept. |
| SQL-05 | Select a missing column. | Shows code 42703, the message and position 8. **Export** is disabled. |
| SQL-06 | In read-only mode run `DELETE`, a `DELETE` inside `WITH`, then two statements at once. | All three are refused. The table still has 3 rows. |
| SQL-07 | `BEGIN`, delete all rows, **Rollback**. Repeat with **Commit**. | The tab shows **TX** while open. 3 rows remain after rollback, 0 after commit. |
| SQL-08 | `BEGIN`, then divide by zero. | Shows **Transaction failed** with **Rollback** and no **Commit**. The tab works after rollback. |
| SQL-09 | Run `pg_sleep(30)` and click **Cancel**. | The statement is cancelled and the session stays usable. |
| SQL-10 | Set `query_timeout_seconds = 1` and run `pg_sleep(30)`. | **Statement cancelled after timeout.** |
| SQL-11 | Select 501 rows. | Shows 500 rows and **Preview limited**. |
| SQL-12 | Select NULL, an empty string, the text `NULL` and HTML. | Only the real NULL is styled as NULL. HTML appears as text. |
| SQL-13 | Export 3 rows as CSV and as JSON Lines. | Both files are written. CSV flattens NULL and escapes `=1+1`. JSON Lines keeps NULL and empty string distinct. |

### Objects

| ID | Steps | Expected |
| --- | --- | --- |
| OBJ-01 | Press `Ctrl+P`, type `rilo_ui.items`, press Enter twice. | Finds the table, view and materialized view. A new tab previews 3 rows. An unknown name shows **No matching objects**. |
| OBJ-02 | Open **… → Details** on `items`. | Lists the columns, the primary key and `items_name`. |
| OBJ-03 | Generate UPDATE, DELETE, INSERT and DDL. | Each opens in a new tab without running. UPDATE and DELETE end in `WHERE false`. |
| OBJ-04 | **Copy schema**, then **Copy**. | Copies names and types without row values. |
| OBJ-05 | Open **…** on each object, then on the table in read-only mode. | **Import CSV** is enabled only for the writable table. |
| OBJ-06 | Create a table, then **Refresh objects**. Collapse the schema. | The table appears after refreshing and collapsing hides it. |
| OBJ-07 | Click **Activity** after a query. | Lists sessions named `Rilo`. |
| OBJ-08 | Import 2 valid rows. Import a file whose second row repeats a key. | The question shows target and first row, then 2 rows are in the table with an empty string kept. The bad file names data row 2 and adds nothing. |

### Tabs, drafts and settings

| ID | Steps | Expected |
| --- | --- | --- |
| TAB-01 | Run `pg_backend_pid()` in two tabs and on a connection to `template1`. Switch back. | Three different PIDs. Each tab keeps its result, its session and its database. |
| TAB-02 | Delete rows in a transaction and close the tab. Dismiss, then **Discard and close**. Close an empty tab. | Dismissing keeps the tab. Discarding rolls back, leaving 3 rows. The empty tab closes without a question. |
| DRF-01 | Write SQL, quit, restart, then discard the tab. | One `.sql` file holds the exact text. Restart restores it disconnected and without results. Discarding deletes the file. |
| DRF-02 | Make the draft folder unusable and quit. | Rilo reports the failure. Closing the message keeps the SQL and shows **Autosave failed**. **Quit without saving** closes Rilo. |
| DRF-03 | Edit SQL and let three minutes pass. The test moves the clock. | The `.sql` file is written and the **Unsaved** mark disappears. |
| DRF-04 | Make one of two drafts unwritable, edit both and quit. | Rilo reports the failure. The other draft is saved. |
| DRF-05 | Make one of two drafts unreadable and start Rilo. | Rilo names the file and restores the other tab. |
| SET-01 | Turn on **Disconnect the previous database…**. Connect to two databases. Restart. | The first disconnects and keeps its tab. The setting is still on after the restart. |
| SET-02 | Save a draft, then **Choose folder…**. Cancel, choose again and save settings. Edit, quit and restart. | Cancelling changes nothing. The draft is copied on save. Later edits go only to the new folder and are restored from it. The old file is unchanged. |
| LAY-01 | Move both dividers with arrow keys. Double-click the results divider. | The panes resize. Double-click restores 60%. |
| LAY-02 | Click **Maximize**, then **Restore**. Repeat with **Settings** open. Click **Close window**. | The window and the button change, also over a dialog. Rilo closes. |

## Manual cases

These need native windows. An agent needs desktop control, not a browser.

1. Start a disposable server:

   ```sh
   podman run -d --rm --name rilo-manual -e POSTGRES_PASSWORD=rilo-disposable -p 55432:5432 postgres:18-alpine
   ```

   If `127.0.0.1:55432` refuses connections on Podman for Windows, use the `inet` address from `wsl -d podman-machine-default ip -4 -o addr show eth0` as the host. For an existing server, ask its owner which database is safe to change.
2. Run `make launch-clean`. If **Databases** lists any connection, stop: this is not a clean session.
3. Add a connection as user `postgres` with **Use TLS** and **Read-only mode** off.
4. Run this script with the arrow beside **Run**, then click **Refresh objects**:

   ```sql
   CREATE TABLE people (name text, note text);
   INSERT INTO people VALUES ('Ann', NULL), ('Bob', '=1+1');
   ```

Record each ID as pass, fail or not run, with what appeared on screen. Do not mark a case as passed from reading the code. Afterwards close Rilo and run `podman stop rilo-manual`.

| ID | Steps | Expected |
| --- | --- | --- |
| MAN-01 | Run `SELECT * FROM people`. Export as CSV, then JSON Lines. Open both files. | CSV has an empty cell for NULL and `'=1+1`. JSON Lines has `null` and `"=1+1"`. |
| MAN-02 | Export to an existing file. Answer **No** to the replace question. Save again and answer **Yes**. | **No** leaves the file unchanged. **Yes** replaces it without a second question. |
| MAN-03 | Save a CSV with header `name,note` and rows `Cid,` and `Dee,hi`. Use **… → Import CSV** on `people` and confirm. | The question shows the target, columns and first row. Rilo reports 2 rows appended. Cid's note is an empty string, not NULL. |
| MAN-04 | **Settings → Choose folder…**, pick an empty folder, **Save settings**. | Open tabs are copied there as `.sql` files. The old files remain. |
| MAN-05 | Disconnect. Open **Edit connection → Edit advanced file**. | A TOML template opens in the text editor with a 30 minute idle timeout. |
| MAN-06 | Click **Show usage guide**. | The file manager opens with `SKILL.md` selected. |
| MAN-07 | Reconnect. Run `BEGIN` and close the window. Answer **No**, then close again and answer **Yes**. | Rilo warns about the open transaction both times. **No** keeps it running, **Yes** closes it. |
| MAN-08 | With `RILO_DATA_DIR` set to one folder, launch `build/bin/Rilo.exe` twice. Minimize the first window before the second launch. | The first window returns. No second window opens. |
| MAN-09 | Drag the window by an empty part of the header. Double-click the header, then drag it down. Right-click the header. Drag the top edge. Press `Win+Left`. | The window moves, maximizes, restores with the **Maximize** icon, shows the window menu, resizes and snaps. |

## Adding a case

Give the test the next ID in its group and add a row here in the same change. Find elements by role and visible label, falling back to an existing `id`. Assert what the user sees or what the database contains.
