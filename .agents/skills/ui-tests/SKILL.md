---
name: ui-tests
description: Run Rilo's manual UI cases (MAN-*) on the real desktop, the ones Playwright cannot cover. Use when asked to run the UI tests or a manual case, to add or change a UI test case, or to start Rilo without the user's saved connections.
---

# Rilo UI tests

- **Asked to run this skill:** run all [manual cases](#manual-cases), or only the ones named. They need desktop control.
- **Automated cases** need no agent. Anyone runs them with `make test-ui`, which takes about 4 minutes. While changing the UI, run only the affected cases by ID. Run the full suite only when asked for it.
- **New behavior:** update or [add cases](#adding-a-case), including its error messages.

If a case fails, find the cause before changing its expectation. A case that fails only sometimes is still a failure.

Playwright drives the real Go backend and the built frontend against real PostgreSQL, ClickHouse, MongoDB, Cassandra, Vertica and Redis servers. The cases below are automated in [rilo.spec.ts](../../../frontend/e2e/rilo.spec.ts). Native dialogs are out of Playwright's reach. The test build answers file and folder dialogs with a path from the test, and everything after the dialog is real. A [short list](#manual-cases) for the dialogs themselves is run by hand or by an agent that can control the desktop.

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

The window opens off screen and never takes the keyboard, so you can keep working. Screenshots and page snapshots of failures go to `rilo-ui-results` in the system temporary folder.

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
| CON-01 | Launch with no profiles. Click **Add a connection**. | Footer shows **Disconnected**. **Database info** and **Activity** are disabled. The empty Host field shows `e.g. 127.0.0.1`. Test connection focuses the required field and leaves it empty. Port is 5432, database `postgres`. **Use TLS** and **Read-only mode** are on, **Remember** is off. |
| CON-02 | Toggle **Use TLS**. Set **Environment** to Prod. Turn **Read-only mode** off, connect and edit the connection. | Disabled TLS and enabled writes each use the danger color. Turning both safeguards on clears the warnings. The writable header uses the danger color in both themes. The alias placeholder follows the environment and shows **R/O** only in read-only mode. Prod checks **Read-only mode**. After turning it off and connecting, the header shows **Writes enabled**, **Databases** shows no lock and the choice is saved. |
| CON-03 | Fill the form. Click **Test connection**, then close. | Shows version, database, user and latency. Nothing is saved or connected. |
| CON-04 | Save & connect with an alias and Prod. Run the starter query. | Header shows alias, **PROD** and **Read-only**. Footer shows version, endpoint and **Unencrypted**. The query returns `postgres`, `postgres`. |
| CON-05 | Connect with a wrong password, a missing database, TLS against a non-TLS server, a closed port. | Each shows its own reason. The form stays usable and Rilo stays disconnected. |
| CON-06 | Save `One`. Duplicate it, try alias `one`, then `Two`. Choose **Edit…** for `Two` and delete it. | The alias check ignores case. The list shows `One` and `Two`, then only `One`. |
| CON-07 | Connect with **Remember** on. Disconnect and reconnect without typing a password. Turn TLS on and save. | Reconnect works. `profiles.json` contains no password. The TLS change asks for the password again. |
| CON-08 | Run a query, **Disconnect**, then **Reconnect**. | SQL and results stay while **Run** is disabled. Queries work after reconnecting. |
| CON-09 | Run `BEGIN`. Disconnect. Roll back and disconnect. | The first attempt is refused because of the open transaction. The second succeeds. |
| CON-10 | Set `idle_timeout_minutes = 1`, connect and wait. | Rilo disconnects within 100 seconds and offers **Reconnect**. |
| CON-11 | Set `connect_timeout_seconds = 0` and connect. | The error states the allowed range. |
| CON-12 | Connect with **Remember** on. Edit the connection, type a wrong password and **Save & connect**. Reconnect without typing one. | The first attempt fails. The remembered password still works. |
| CON-13 | Run a query, disconnect, change **Database** and save. | The old results are cleared. The SQL stays. |
| CON-14 | Save two databases and connect to a third. Drag it above the first and then below it. Press `Alt+Down`, then `Alt+Up`. | The list follows each move and keeps the focus on the moved row. The database stays connected. `profiles.json` has the new order. |
| CON-15 | Right-click a connected database and choose **Duplicate**. Rename the copy with **Edit connection**, then open its menu with `Shift+F10` and choose **Delete**. | While connected, **Edit connection** and **Delete** are disabled and the menu says why. Delete asks first. The list follows each step and the first database stays connected. |
| CON-16 | Connect similarly named Prod and Test profiles. Choose the active name, switch from the header and disconnect Test from its row menu. | Both show Orders then North America. TEST adds Preview on the third line. PROD omits the repeated Production suffix. Focus reveals the full target. The Connect warning for Writes enabled uses the danger color in both themes. Name clicks focus the session. Both dialogs show TEST while the active header remains PROD. |
| CON-17 | Enter PostgreSQL details, switch to SQLite, enter a file, and switch back and forth. | Each engine restores its own endpoint. The password stays empty. |
| CON-18 | Cancel a slow test with Escape, then cancel Save & connect and retry against a local test listener. | The timeout is explained. Cancelling a test saves nothing. A saved profile stays saved once, with a connection error and Retry connection. The previous database still works. |
| CON-19 | At 820×620, open Connections with 12 saved profiles and scroll to the last row. Filter by host, database and alias. Move with arrow keys. Escape from Edit and New, and use Back after Duplicate. | Tags and actions align. The header and search stay fixed. “No matching connections. Try another name, database or host.” appears just below the search field and disappears on a match. Each server shows its endpoint and focus reveals the user. Escape from Delete restores the unsaved edit and focus on Delete. Back restores the search, scroll position and originating profile. The sidebar search button opens the focused filter. Enter opens a single match. |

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
| SQL-03 | Click **Script…** beside **Run**, then **Run script**. | The preview identifies the actual server, environment and write access for an alias. It shows the whole script. The selector lists both results and switches between them. |
| SQL-04 | Run a query, edit it, click the source link. | The link reads **Earlier SQL** and shows the original. The edit is kept. |
| SQL-05 | Select a missing column. | Shows code 42703, the message and position 8. **Export** is disabled. |
| SQL-06 | In read-only mode run `DELETE`, a `DELETE` inside `WITH`, a script with `COMMIT` before `DELETE`, then two `SELECT`s at once. | The first three are refused and the script names statement 2. The two queries give two results. The table still has 3 rows. |
| SQL-07 | `BEGIN`, delete all rows, **Rollback**. Repeat with **Commit**. | The tab shows **TX** while open. 3 rows remain after rollback, 0 after commit. |
| SQL-08 | `BEGIN`, then divide by zero. | Shows **Transaction failed** with **Rollback** and no **Commit**. The tab works after rollback. |
| SQL-09 | Run `pg_sleep(30)` and click **Cancel**. | **Cancelling…** appears immediately and Cancel disables until the run ends. The statement is cancelled and the session stays usable. |
| SQL-10 | Set `query_timeout_seconds = 1` and run `pg_sleep(30)`. | **Statement cancelled after timeout.** |
| SQL-11 | Select 501 rows. Set **Row limit** to 501, then 99999, then clear it. | Shows 500 rows and **Preview limited**, then all 501. Focus explains the limit applies to the next run or page in any tab. The footer announces “Row limit adjusted to 10000” for 99999 and “Row limit adjusted to 500” when cleared. |
| SQL-12 | Select NULL, an empty string, the text `NULL` and HTML. | Only the real NULL is styled as NULL. HTML appears as text. |
| SQL-13 | Export 3 rows as CSV and as JSON Lines. Cancel a save and try to save inside an existing file. | Both successful saves show the count and filename in the footer. Cancellation gives no confirmation. A failed write shows Request failed. CSV flattens NULL and escapes `=1+1`. JSON Lines keeps NULL and empty string distinct. |
| SQL-14 | Type `SELECT * FROM ite`, press Enter and run. Type `SELECT * FROM rilo_ui.`, then `SELECT * FROM rilo_ui.items x WHERE x.`. Add a column and type its name in an `UPDATE`. | `items` is suggested first and inserted as `rilo_ui.items`. The dots list only the three objects of that schema and the three columns. The new column is suggested. |
| SQL-15 | Right-click cells and copy a value, one row, and rows 1 and 3 selected by their numbers. Open Copy 2 rows with Enter, use ArrowDown and Enter for JSON Lines and verify the menu closes. Run the copied `INSERT`. | Query results is a multiselectable grid. Its selected row count is available by accessibility role. A successful copy reports its row count and format. Values and rows are copied as CSV, JSON Lines and `INSERT` with the name of the table. A row outside the selection is copied alone. **Copy value** is disabled for NULL. In a new result, Shift selects from the first row. |
| SQL-16 | Double-click a JSON value and click **Copy**. Move to a long text with the arrow key and press Enter. | JSON is spread over lines with its numbers exact, and the original is copied. The long text is shown whole. |
| SQL-17 | Select 12,000 rows of a temporary table with a comment before the query, edit the SQL, select a displayed row and open **Export displayed**. Toggle **Export all rows** and check the scope changes between the full rerun and 500 displayed rows. Export all as **CSV**. Repeat with a slow query and **Cancel**, and with `INSERT … RETURNING`. Open the dialog in a transaction and for a complete result. | Switching back to displayed rows points to **Copy 1 row**. The file has every row of the query that ran and the grid keeps its 500. The cancelled export and the refused write leave the file alone. In a transaction the dialog says why all rows are not offered. |
| SQL-18 | Select 1,200 rows of a temporary table. Focus **Next rows**, edit the SQL and advance twice, then go back. Open **Export** on the last page. Try paging `INSERT … RETURNING` and a query in a transaction. | **Reruns query** and the ordering warning explain paging. Rows 501–1000 and 1001–1200 come from the original query. The last page still offers full export. Page a refused write from row 451. “Couldn’t load the page. Still showing 500 rows.” and the read-only error stay visible even when the grid is hidden. Scroll position is preserved and a new query clears the message. A transaction disables paging and hides the rerun cue. After disconnecting, both paging and full export advise “Reconnect and run the original query again.” |
| SQL-19 | Block the test clipboard and copy rows 2 and 3 as CSV. Restore it and choose **Retry copy**. | The dialog identifies the selection and format, reports “Clipboard unavailable” and focuses Retry copy. The same two rows reach the clipboard as CSV and the footer confirms the copy. |

### SQLite

The tests create the database files with Node's own SQLite.

| ID | Steps | Expected |
| --- | --- | --- |
| LITE-01 | Choose **SQLite**. Cancel **Choose file…**, then pick a file. Test, connect, run the starter query, disconnect and reconnect. | The filename stays visible above the full path and updates when typed or chosen. The form has no host, username, password or TLS. The alias placeholder is **R/O** and the file name. Badge, header and footer show SQLite and the path. **Databases** shows the read-only lock. **Database info** shows the size of the file and **Activity** is disabled. Reconnecting asks for no password. |
| LITE-02 | Connect with a relative path, a missing file and a text file. | Each shows its own reason. The missing file is not created. |
| LITE-03 | Preview a table, copy a row as `INSERT`, open **Details**, type an alias and a dot, roll back a `DELETE`, import 2 valid rows, then a file that repeats a unique name. | A BLOB shows as `X'00FF'`. The columns are suggested. The rollback restores the rows. The bad file names data row 2 and adds nothing. |
| LITE-04 | In read-only mode run `DELETE` and `WITH … DELETE`. | Both are refused, **Import CSV** is disabled and the file is unchanged. |
| LITE-05 | Run a `CREATE TRIGGER` with the cursor in it. Select a missing column. Cancel an endless query. | The whole trigger runs as L1–4. The error shows position 8. **Statement cancelled.** |
| LITE-06 | Save three SQLite profiles with Orders in a filename, a folder and an alias respectively. Search for ORDERS, navigate with Down and clear the search. | The alias appears first. The filename and matching full path are emphasized. Keyboard focus follows the displayed order. Clearing restores saved order and short filenames. |

### ClickHouse

These start a second container, `rilo-ui-test-clickhouse`, from `clickhouse-server:26.8-alpine`. To use an existing server, set `RILO_TEST_CLICKHOUSE_PORT` to its HTTP port and `RILO_TEST_CLICKHOUSE_PASSWORD` to the password of `default`. The tests drop and recreate the `rilo_ui` database. They are skipped when only `RILO_TEST_PORT` is set.

| ID | Steps | Expected |
| --- | --- | --- |
| CH-01 | Choose **ClickHouse**. Toggle **Use TLS** with the usual port, then with another. Test, connect, run the starter query and open **Activity** and **Database info**. | The port follows TLS between 8443 and 8123 and another port stays. Badge and footer show ClickHouse. Activity lists running queries. Database info lists users, roles, grants, functions, disks and cluster nodes. |
| CH-02 | Connect with a wrong password, a missing database and TLS against a non-TLS port. | Each shows its own reason. The last one names the usual ports. Rilo stays disconnected. |
| CH-03 | Preview a table, copy a row as `INSERT`, open **Details**, generate UPDATE, type an alias and a dot, import 2 valid rows, then a file with a bad number. | Details lists types and keys. The draft is `ALTER TABLE … UPDATE`. The columns are suggested. The question says there is no transaction. The bad file names data row 2 and column id and adds nothing. |
| CH-04 | In read-only mode run `CREATE`, `WITH … INSERT INTO FUNCTION`, `SET readonly = 0` and a query with `SETTINGS`. | The first three are refused. The query runs. |
| CH-05 | Run a script with `SET`, a `#` comment and a missing column. Read the setting again. Cancel an endless query and read it once more. | The error names statement 3 and code 47, and the fourth does not run. The setting lasts in the tab, also after **Statement cancelled.** |

### MongoDB

These start a container named `rilo-ui-test-mongodb` from `mongo:9.0`. To use an existing server, set `RILO_TEST_MONGODB_PORT` to its port and `RILO_TEST_MONGODB_PASSWORD` to the password of `root`. The tests drop and recreate the `rilo_ui` database. They are skipped when only `RILO_TEST_PORT` is set.

| ID | Steps | Expected |
| --- | --- | --- |
| MDB-01 | Choose **MongoDB**. Test without a username, then with one. Connect, run the starter command and open **Activity** and **Database info**. | Port is 27017 and database `test`. The first test says that the server requires a username. Badge and footer show MongoDB. Activity explains which operations it lists. Database info lists the size, users and roles. |
| MDB-02 | Connect with a wrong password, then with TLS against a non-TLS server. | Each shows its own reason. Rilo stays disconnected. |
| MDB-03 | Create a collection, an index and a view in a script. Preview, select both documents, check Copy 2 documents, export, open **Details**, generate a delete and type a command. | The objects appear by themselves. Documents keep 64-bit integers and field order. The export dialog points to **Copy 2 documents**. The footer confirms “2 documents exported to items.jsonl”. Only **JSON Lines** is offered for export and copying. The draft deletes nothing. Collections and fields are suggested. **Import CSV** is disabled. |
| MDB-04 | In read-only mode run `insert` and an `aggregate` with `$out`. | Both are refused and nothing is written. |
| MDB-05 | Run the second of two commands, a script with a duplicate key, a shell method and invalid text. Cancel a slow query. | The error names command 2 and the third does not run. The others explain the notation or name the line. **Statement cancelled.** |

### Cassandra

These start a container named `rilo-ui-test-cassandra` from `cassandra:5.0`, which takes about a minute. To use an existing server, set `RILO_TEST_CASSANDRA_PORT` to its port and `RILO_TEST_CASSANDRA_PASSWORD` to the password of `cassandra`. It needs materialized views turned on. The tests drop and recreate the `rilo_ui` keyspace. They are skipped when only `RILO_TEST_PORT` is set.

| ID | Steps | Expected |
| --- | --- | --- |
| CAS-01 | Choose **ScyllaDB**, then **Cassandra**. Test without a username, then with one. Connect, run the starter query and open **Activity** and **Database info**. | Port is 9042 and **Keyspace** `system` for both. The first test says that the server requires a username. Badge and footer show Cassandra. Activity lists Rilo's own connections. Database info lists keyspaces, nodes, roles and permissions. |
| CAS-02 | Connect with a wrong password, a missing keyspace and TLS against a non-TLS server. | A saved profile gets a Retry connection action alongside the specific error. Rilo stays disconnected. |
| CAS-03 | Preview a table, copy a row as `INSERT`, open **Details**, generate and run DELETE, type a keyspace and a dot, then part of a column. Import 2 rows, one with an existing key, then a file with a bad number. | The draft names the whole key and running it asks for values. Tables and columns are suggested and `"Day"` is quoted. The question says that existing keys are replaced. The bad file names data row 2. |
| CAS-04 | In read-only mode run `CREATE KEYSPACE`, a batch and `DESCRIBE`. | The first two are refused. The last one runs. |
| CAS-05 | Run a script with `USE` and a batch, then one with a missing column, then `USE` with a missing keyspace. | The batch runs as one statement. The error names statement 2 and code 2200, and the third does not run. The keyspace of the tab stays. |

### Vertica

These start a container named `rilo-ui-test-vertica` from `opentext/vertica-k8s:25.3.0-8-minimal`, which runs under the license of Vertica Community Edition. To use an existing server, set `RILO_TEST_VERTICA_PORT` to its port and `RILO_TEST_VERTICA_PASSWORD` to the password of `dbadmin`. It needs a database `rilo` and no TLS. The tests drop and recreate the `rilo_ui` schema. They are skipped when only `RILO_TEST_PORT` is set.

| ID | Steps | Expected |
| --- | --- | --- |
| VER-01 | Choose **Vertica**. Test with TLS, then without. Connect, run the starter query and open **Activity** and **Database info**. | Port is 5433 and **Username** `dbadmin`. The first test says that the server does not offer TLS. Badge and footer show Vertica. Database info lists the database, nodes, users, roles, grants and resource pools. |
| VER-02 | Connect with a wrong password, then with a missing database. | A saved profile gets a Retry connection action alongside the specific error. Rilo stays disconnected. |
| VER-03 | Preview a table, copy a row as `INSERT`, open **Details**, generate and run UPDATE, type a schema and a dot, then part of a column. Import 2 rows, then a file with a bad number. | Details has **Projections**. Running the draft asks for values. Tables and columns are suggested and `"number"` is quoted. The bad file names data row 2 and adds nothing. |
| VER-04 | In read-only mode run `CREATE SCHEMA`, `SELECT … INTO TABLE` and `WITH`. | The first two are refused. The last one runs. |
| VER-05 | Run a script that fails in a transaction and roll back. Run `COPY … FROM LOCAL`. Cancel a slow query. Run `TRUNCATE` in a transaction. | The error names statement 3, and **Commit** and **Rollback** stay. The rows are back. Rilo does not send the file. **Statement cancelled.** `TRUNCATE` ends the transaction, so **Commit** disappears. |

### Redis

These start a container named `rilo-ui-test-redis` from `redis:8-alpine`. To use an existing server, set `RILO_TEST_REDIS_PORT` to its port and `RILO_TEST_REDIS_PASSWORD` to the password of the user `default`. The tests empty database 15. They are skipped when only `RILO_TEST_PORT` is set.

| ID | Steps | Expected |
| --- | --- | --- |
| RED-01 | Choose **Redis**. Test without a password, then with one. Connect, run the starter command and open **Activity** and **Database info**. | Port is 6379 and database `db0`. The first test says that the server requires a password. Badge and footer show Redis. Activity lists Rilo's own connections. Database info lists the server, databases, users and modules. |
| RED-02 | Connect with a wrong password, a database that is no number, one that does not exist, and TLS against a non-TLS server. | Each shows its own reason. Rilo stays disconnected. |
| RED-03 | Add keys in a script. Preview a text and a hash, export, open **Details**, generate a delete and type a command with a key and a field. | The keys appear by themselves with their types, grouped by prefix. The hash shows field and value. There is no copy as `INSERT`. **Import CSV** is disabled. The draft is a comment. Commands, keys and fields are suggested, and a field with a space is quoted. |
| RED-04 | In read-only mode run `SET`, `EVAL_RO` and `CONFIG SET`. | All are refused and nothing is written. |
| RED-05 | Run the second of two commands, a script with a wrong type, an unfinished text and `MONITOR`. Roll back and commit a `MULTI`. Cancel `BLPOP`. | The error names command 2 and the third does not run. The others explain the reason. Only the commit changes the value. The message says that the command was cancelled and may still be applied. |

### Objects

| ID | Steps | Expected |
| --- | --- | --- |
| OBJ-01 | Press `Ctrl+P`, type `rilo_ui.items`, press Enter twice. | Finds the table, view and materialized view. A new tab previews 3 rows. An unknown name shows **No matching objects**. |
| OBJ-02 | Open **… → Details** on `items`. | Lists the columns, the primary key and `items_name`. |
| OBJ-03 | Generate UPDATE, DELETE, INSERT and DDL. | Each opens in a new tab without running. UPDATE and DELETE end in `WHERE 1 = 0`. |
| OBJ-04 | **Copy schema**, then **Copy**. | Copies names and types without row values. |
| OBJ-05 | Open **…** on each object, then on the table in read-only mode. | **Import CSV** is enabled only for the writable table. |
| OBJ-06 | Create a table. Drop it in a transaction, then **Commit**. Create a table from another session, then **Refresh objects**. Collapse the schema. | The first table appears by itself and leaves only after the commit. The other one appears after refreshing. Collapsing hides it. |
| OBJ-07 | Click **Activity** after a query. Click **Refresh** after another session opens, then after it closes. | The row-number header has no selection button. Lists sessions named `Rilo` with the time connected and the time in their state. The other session appears, then disappears. |
| OBJ-08 | Import 2 valid rows. Import a file whose second row repeats a key. | The question shows target and first row, then 2 rows are in the table with an empty string kept. The bad file names data row 2 and adds nothing. |
| OBJ-09 | Click **Database info**. | The read-only tables have plain row-number headers. Lists the database with its size, the extensions, and the roles with their attributes. |
| OBJ-10 | Open a schema with a function, a sequence, a type and a trigger. Double-click the function and click **Open in new tab**. Open **Details** on the type and on the table. | The three groups start closed. The definition opens in a tab without running. A type offers only **Details**. The table lists its trigger. |

### Tabs, drafts and settings

| ID | Steps | Expected |
| --- | --- | --- |
| TAB-01 | Run `pg_backend_pid()` in two tabs and on a Test connection to `template1`. Switch back. | Three different PIDs. Only the active query is marked current. Close buttons identify the query and database. Tabs show the engine badge, and **TEST** or else the host. Each tab keeps its result, its session and its database. |
| TAB-02 | Delete rows in a transaction and close the tab. Dismiss, then **Roll back and close**. Close an empty tab. | Dismissing keeps the tab. Closing rolls back, leaving 3 rows. The empty tab closes without a question. |
| TAB-03 | Open 12 tabs. Click the arrow and choose `Query 2`. Open the list again, then narrow and widen the window. Close tabs until the arrow disappears. | Only whole tabs show and nothing scrolls. The button immediately after the tabs shows the hidden count followed by “more” and opens their list. The open tab is always visible. Resizing closes the list. |
| TAB-04 | Double-click a tab and name it `Sales: May/June`. Close another tab from its right-click menu. Quit, restart and rename the first tab to `<b>Later`. | The close button includes the new name. The name returns after the restart. HTML in a name appears as text. The tab has one `.sql` file, which carries its name. |
| TAB-05 | Close an unused query, a preview, and two tabs with own SQL on different databases, one of them named. Open the second database, search the list and reopen its tab. Delete the other one. Block the closed folder and close the last tab. | Only the two tabs with own SQL are listed. The list opens by itself with the current database first. The reopened tab replaces the unused query. Deleting needs a second click and removes the file. A tab disappears before its file has moved, and returns with its SQL if that fails. |
| TAB-06 | Select row 300 with Shift+Space, extend with Shift+Down, open Export, return with Tab and shrink with Shift+Up. Switch results and databases, hide Results and return. Press Tab, Down, Escape and Shift+Tab. | Selected row numbers are legible in both themes. Export displayed explains that all 500 rows are included and points to **Copy 2 rows** for the selection. The result restores row 300, then Down focuses 301. Escape clears selection without moving focus. Shift+Tab reaches Select all displayed rows. Space selects all 500, Enter clears them and Tab returns to row 301. Shift+Down then selects only rows 301–302. Repeated Ctrl+A keeps all 500 selected until Escape. A new run starts fresh. Scroll to row 200 without selecting, tab into Results and press Shift+Down. Only rows 200–201 are selected. Clicking row number 6 and pressing Shift+Down selects only rows 6–7. |
| DRF-01 | Write SQL, quit, restart, then close the tab. | One `.sql` file holds the exact text. Restart restores it disconnected and without results. Closing moves the file to the folder `closed` without a question. |
| DRF-02 | Make the draft folder unusable and quit. | Rilo reports the failure. Closing the message keeps the SQL and shows **Autosave failed**. **Quit without saving** closes Rilo. |
| DRF-03 | Edit SQL and let three minutes pass. The test moves the clock. | The `.sql` file is written and the **Unsaved** mark disappears. |
| DRF-04 | Make one of two drafts unwritable, edit both and quit. | Rilo reports the failure. The other draft is saved. |
| DRF-05 | Make one of two drafts unreadable and start Rilo. | Rilo names the file and restores the other tab. |
| DRF-06 | Write SQL, close the tab and quit while a slow disk still moves its file. | Rilo waits for the file. The closed folder holds the exact SQL. |
| SET-01 | Turn on **Disconnect the previous database…**. Connect to two databases. Restart. | The first disconnects and keeps its tab. The setting is still on after the restart. |
| SET-02 | Save a draft, then **Choose folder…**. Cancel, choose again and save settings. Edit, quit and restart. | Cancelling changes nothing. The draft is copied on save. Later edits go only to the new folder and are restored from it. The old file is unchanged. |
| SET-03 | Switch the system between light and dark. Choose **Dark**, restart, then choose **Light** and **System**. | **System** follows the change at once. A chosen theme applies on save, ignores the system and is still used after the restart. |
| LAY-01 | Move the workspace width and Results dividers with arrow keys. Double-click the results divider. | The panes resize. Double-click restores 60%. |
| LAY-02 | Click **Maximize**, then **Restore**. Repeat with **Settings** open. Click **Close window**. | The window and the button change, also over a dialog. Rilo closes. |
| LAY-06 | Drag the divider between Databases and Objects by 140px. Use Up and Down, enlarge the window, drag to the limit and double-click. | Databases gains 140px and Objects gives up 140px. Arrow keys resize the panes. The divider reports its percentage. The split scales with the window, search and the tree remain usable, and double-click returns to automatic height. |
| LAY-05 | At 820×620 focus the far-right cell on row 26 of a wide result, press Shift+Space and move two cells left. | The row number and Select all stay pinned. The number shares the selected row’s background. Focused data stays clear of the row number. |
| LAY-03 | Resize the results, then click **Hide results**. Run a query, click **Show results**, hide them again and run a query that fails. | The editor takes the space. The row count and time still appear. The results return at the same height, and by themselves for the error. |
| LAY-04 | At 820×620, run a limited preview, open Settings and widen the sidebar. In dark mode open New connection, turn off both safeguards and test a wrong password. | Window controls, **Script…** and Results controls remain reachable. **1 more** identifies the hidden tab. Enabled writes use the dark theme danger color. Row limit help opens above the entire Results bar. New query and Run have tooltip hints. The endpoint remains visible and the gutter uses the secondary text color. Remember, Alias and Environment fit without scrolling. Placeholder text uses the secondary color. Safety warnings, actions and the authentication error stay visible. |

### About

A local server answers in place of GitHub.

| ID | Steps | Expected |
| --- | --- | --- |
| ABT-01 | Click **About**, then **Check for updates** while GitHub refuses, has the same version and has a newer one. Click **Open download page** and **Open GitHub page**. | Shows **Development build**. The three checks show the reason, **Rilo is up to date** and the new version. Only the last one offers the download page. Both pages have the right address. |

## Manual cases

These need native windows. An agent needs desktop control, not a browser.

1. Start a disposable server:

   ```sh
   podman run -d --rm --name rilo-manual -e POSTGRES_PASSWORD=rilo-disposable -p 55432:5432 postgres:18-alpine
   ```

   If `127.0.0.1:55432` refuses connections on Podman for Windows, use the `inet` address from `wsl -d podman-machine-default ip -4 -o addr show eth0` as the host. For an existing server, ask its owner which database is safe to change.
2. Run `make launch-clean`. If **Databases** lists any connection, stop: this is not a clean session.
3. Add a connection as user `postgres` with **Use TLS** and **Read-only mode** off.
4. Run this script with **Script…** beside **Run**:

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
| MAN-05 | Disconnect. Open **Edit connection → Edit advanced file**. Repeat for a new SQLite connection. | A TOML template opens in the text editor with a 30 minute idle timeout. The SQLite one has only the three timeouts. |
| MAN-06 | Click **Show usage guide**. Click **About**, then **Show licenses** and **Open GitHub page**. | The file manager opens with `SKILL.md` selected, then with `THIRD-PARTY-NOTICES.txt`. The browser opens the repository. |
| MAN-07 | Reconnect. Run `BEGIN` and close the window. Answer **No**, then close again and answer **Yes**. | Rilo warns about the open transaction both times. **No** keeps it running, **Yes** closes it. |
| MAN-08 | With `RILO_DATA_DIR` set to one folder, launch `build/bin/Rilo.exe` twice. Minimize the first window before the second launch. | The first window returns. No second window opens. |
| MAN-09 | Drag the window by an empty part of the header. Double-click the header, then drag it down. Right-click the header of the normal window, then of the maximized one. Drag the top edge. Press `Win+Left`. | The window moves, maximizes, restores with the **Maximize** icon, resizes and snaps. The window menu offers **Move**, **Size** and **Maximize** on a normal window and only **Restore** of these four on a maximized one. |
| MAN-10 | Add a connection, choose **SQLite** and click **Choose file…**. Pick a `.db` file, then **Save & connect**. | The dialog lists only SQLite files until **All files** is chosen. The path fills in, Rilo connects and the tables appear. |
| MAN-11 | Run `SELECT * FROM (VALUES ('Zoë', 'Привет'), ('Bob', E'two\nlines')) AS v(name, note);`. Right-click `Привет` and choose **Copy value**. Select both rows by their numbers, then copy them as CSV and as `INSERT`. Paste into Notepad after each copy. | Each paste shows the last copied text with every letter intact. CSV has the header `name,note` and two rows. `INSERT` names `table_name` and both rows. `two` and `lines` are on separate lines in both, inside quotes. |
| MAN-12 | Right-click the connection and choose **Duplicate** twice, saving each under its own alias. Drag the last database above the first with the mouse, then below the second. Drag one and drop it on the editor. | A line shows where the database will land, and it lands there. Dropping it on the editor changes neither the order nor the SQL. |

## Adding a case

Give the test the next ID in its group and add a row here in the same change. Find elements by role and visible label, falling back to an existing `id`. Assert what the user sees or what the database contains.
