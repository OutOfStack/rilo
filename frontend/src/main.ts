import { basicSetup } from 'codemirror'
import { HighlightStyle, syntaxHighlighting } from '@codemirror/language'
import { tags } from '@lezer/highlight'
import { EditorState, Facet, Prec } from '@codemirror/state'
import { EditorView, keymap, Decoration, placeholder } from '@codemirror/view'
import * as api from './api'
import type { app, engine } from './api'
import { $, btn, input, icon, escape as h, modal, openMenu } from './ui'
import { notify, reason, show, showResults } from './ui'
import { scanSQL, scope } from './scope'
import type { Scan } from './scope'
import { changed, close, settings } from './drafts'
import { closedTabs } from './closed'
import { connections, databaseOf, endpointOf, environmentTag, shortName, targetOf, targetParagraph } from './connections'
import { catalog, reload, suggest } from './catalog'
import { engineOf } from './engines'
import { browse, countLabel, nounOf, table } from './results'

interface Tab {
  id: string
  profileID: string
  title: string
  named: boolean
  /** Text that Rilo wrote. Closing the tab keeps only other text. */
  given: string
  state: EditorState
  running?: string
  cancelling?: boolean
  out?: engine.Outcome & { pageFailed?: boolean }
  /** What ran, and the connection it ran on. */
  source?: { doc: EditorState['doc']; sql: string; from?: number; label: string; token: string }
  index: number
  /** How many rows come before each page up to the one shown. The first page has none. */
  pages: number[]
  altered?: boolean
}
let token = '',
  target = '',
  serial = 0
let nextRun = 0
let current: Tab
let tabs: Tab[] = []
const recent = new Map<string, Tab>()
const sets = $('sets') as HTMLSelectElement
const editor = new EditorView({ parent: $('editor') })

// States are immutable. The decorations and toolbar share one scan of the document.
const scanner = Facet.define<Scan, Scan>({ combine: ([scan = scanSQL]) => scan })
const ranges = new WeakMap<EditorState, ReturnType<typeof scope>>()
function range(s: EditorState) {
  if (s.selection.ranges.length !== 1) return null
  let r = ranges.get(s)
  if (r === undefined) {
    const { from, to } = s.selection.main
    ranges.set(s, (r = scope(s.doc.toString(), from, to, s.facet(scanner))))
  }
  return r
}
const marker = Decoration.line({ class: 'cm-range' })
const extensions = [
  basicSetup,
  syntaxHighlighting(
    HighlightStyle.define([
      { tag: [tags.keyword, tags.bool, tags.null], color: 'var(--keyword)', fontWeight: '600' },
      { tag: tags.string, color: 'var(--literal)' },
      { tag: tags.number, color: 'var(--number)' },
      { tag: tags.comment, color: 'var(--sub)', fontStyle: 'italic' },
      { tag: tags.invalid, textDecoration: 'underline wavy var(--danger)' },
    ]),
  ),
  EditorView.contentAttributes.of({ 'aria-label': 'SQL editor' }),
  EditorView.decorations.compute(['doc', 'selection'], (state) => {
    const r = range(state)
    if (!r) return Decoration.none
    const lines = []
    for (let i = state.doc.lineAt(r.from).number; i <= state.doc.lineAt(r.to - 1).number; i++)
      lines.push(marker.range(state.doc.line(i).from))
    return Decoration.set(lines)
  }),
  Prec.high(
    keymap.of([
      {
        key: 'Mod-Enter',
        run: () => {
          runSelection()
          return true
        },
      },
    ]),
  ),
  EditorView.updateListener.of((u) => {
    if (u.docChanged || u.selectionSet) {
      current.state = u.state
      if (u.docChanged) changed(current)
      toolbar()
    }
  }),
]

function createTab(
  profileID: string,
  doc: string,
  title = '',
  id = Date.now() + '-' + crypto.getRandomValues(new Uint32Array(1))[0],
): Tab {
  const engine = engineOf(db.profile(profileID))
  const state = EditorState.create({
    doc,
    extensions: [
      extensions,
      scanner.of(engine.scan),
      engine.editor(suggest(() => db.live.get(profileID), engine)),
      profileID ? placeholder(`Write ${engine.text} here…`) : EditorState.readOnly.of(true),
    ],
  })
  const named = !!title
  title ||= profileID ? 'Query ' + ++serial : ''
  return { id, profileID, title, named, given: engine.starter, state, index: 0, pages: [0] }
}
function newTab(doc = '', title = '', run = false, profileID = current.profileID) {
  if (!profileID) return
  const tab = createTab(profileID, doc, title)
  tab.given = doc
  tabs.push(tab)
  changed(tab)
  activate(tab)
  if (run) runSelection()
}
function activate(tab: Tab) {
  current = tab
  if (tab.profileID) recent.set(tab.profileID, tab)
  editor.setState(tab.state)
  selectDatabase()
  renderTabs()
  renderResults()
  if (tab.profileID) editor.focus()
}
async function closeTab(t: Tab, confirmed = false) {
  if (t.running) return
  if (!confirmed && (t.out?.Tx === 'T' || t.out?.Tx === 'E')) {
    show(
      'Close ' + t.title + '?',
      '<p>The open transaction in this tab will roll back.</p><button class="push danger outline" id="rollbackClose">Roll back and close</button>',
    )
    $('rollbackClose').onclick = () => closeTab(t, true)
    return
  }
  modal.close()
  // Hide the tab first, so that nobody edits or runs it while its file moves.
  const at = tabs.indexOf(t)
  tabs.splice(at, 1)
  if (recent.get(t.profileID) === t) recent.delete(t.profileID)
  if (!tabs.length) activate(createTab('', ''))
  else if (t === current) activate(tabs[tabs.length - 1])
  else renderTabs()
  try {
    const connection = db.live.get(t.profileID)
    if (connection) {
      await api.CloseTab(connection.Token, t.id, confirmed)
      // The transaction is gone even if moving the draft fails below.
      t.out = undefined
    }
    const sql = t.state.doc.toString()
    // ponytail: SQL that Rilo wrote counts as the user's after a restart. Keeping too much is safe.
    await close(t, !!sql.trim() && sql !== t.given)
  } catch (err) {
    tabs.splice(at, 0, t)
    activate(t)
    throw err
  }
}
async function reopen(d: app.Draft) {
  await api.ReopenDraft(d.ID, d.ProfileID)
  modal.close()
  const previous = current
  const tab = createTab(d.ProfileID, d.SQL, d.Title, d.ID)
  tab.given = ''
  tabs.push(tab)
  activate(tab)
  // Replace a tab that nobody has used yet.
  if (
    previous.profileID === d.ProfileID &&
    !previous.out &&
    previous.state.doc.toString() === previous.given
  )
    await closeTab(previous)
}
const showClosed = (closed: app.SavedDrafts) =>
  closedTabs(closed, {
    profileID: current.profileID,
    nameOf: (id) => {
      const p = db.profile(id)
      return p ? shortName(p) : 'Deleted connection'
    },
    reopen,
  })
$('closedTabs').onclick = async () => showClosed(await api.ClosedDrafts())
function renameTab(t: Tab) {
  show(
    'Rename tab',
    '<form><label>Name<input id="tabName" maxlength="60" required autocomplete="off" /></label><button type="submit" class="primary push">Rename</button></form>',
  )
  const name = input('tabName')
  name.value = t.title
  name.select()
  document.querySelector('form')!.onsubmit = (e) => {
    e.preventDefault()
    if (!name.value.trim()) return
    t.title = name.value.trim()
    t.named = true
    changed(t)
    modal.close()
    renderTabs()
  }
}
function renderTabs() {
  $('tabs').replaceChildren()
  $('newTab').hidden = !tabs.length
  for (const t of tabs) {
    const tab = document.createElement('div')
    tab.className = 'row tab' + (current === t ? ' active' : '')
    const p = db.profile(t.profileID)
    const label = p ? p.Alias || databaseOf(p) : 'Deleted profile'
    const place = p && (environmentTag(p) || (p.Host && `<span class="host">· ${h(p.Host)}</span>`))
    tab.classList.toggle('offline', !db.live.has(t.profileID))
    tab.title = t.title + '\n' + (p ? targetOf(p) : label)
    tab.innerHTML =
      '<button>' +
      (p ? db.badge(p) : icon('code')) +
      ` <span>${h(label)}</span> ` +
      (place ? place + ' ' : '') +
      '<span></span></button><button class="close">' +
      icon('x') +
      '</button>'
    const [open, close] = tab.querySelectorAll('button')
    if (t === current) open.ariaCurrent = 'true'
    close.ariaLabel = 'Close tab ' + t.title + ' · ' + label
    // The user types this name, so it never becomes HTML.
    open.lastElementChild!.textContent =
      '· ' +
      t.title +
      (t.running ? ' …' : t.out?.Tx === 'T' ? ' · TX' : t.out?.Tx === 'E' ? ' · Failed' : '')
    // Drawing the tabs again would lose the second click of a double-click.
    open.onclick = () => (t === current ? editor.focus() : activate(t))
    open.ondblclick = () => renameTab(t)
    tab.oncontextmenu = (e) => {
      $('tabMenuName').textContent = t.title
      btn('tabClose').disabled = !!t.running
      $('tabRename').onclick = () => renameTab(t)
      $('tabClose').onclick = () => closeTab(t)
      openMenu($('tabMenu'), e)
    }
    close.disabled = !!t.running
    close.onclick = () => closeTab(t)
    $('tabs').append(tab)
  }
  fitTabs()
}
$('newTab').onclick = () => newTab()
const tabElements = () => [...$('tabs').children] as HTMLElement[]
let firstTab = 0
// Shows the whole tabs that fit, always with the open one. The rest go to the list behind the arrow.
function fitTabs() {
  const list = tabElements(),
    more = $('moreTabs'),
    active = tabs.indexOf(current)
  for (const el of list) el.hidden = false
  more.hidden = true
  const widths = list.map((el) => el.getBoundingClientRect().width)
  const fits = (from: number, to: number) =>
    widths.slice(from, to).reduce((sum, width) => sum + width, 0) <=
    $('tabs').getBoundingClientRect().width + 0.5
  more.hidden = fits(0, list.length)
  firstTab = Math.max(0, Math.min(firstTab, active))
  while (firstTab < active && !fits(firstTab, active + 1)) firstTab++
  while (firstTab > 0 && fits(firstTab - 1, list.length)) firstTab--
  let end = active + 1
  while (end < list.length && fits(firstTab, end + 1)) end++
  list.forEach((el, i) => (el.hidden = i < firstTab || i >= end))
  const count = list.length - (end - firstTab)
  more.querySelector('span')!.textContent = count + ' more'
  more.title = more.ariaLabel = count + (count === 1 ? ' more tab' : ' more tabs')
}
new ResizeObserver(() => {
  $('tabList').hidePopover()
  fitTabs()
}).observe($('tabBar'))
// The buttons would keep closed tabs in memory.
$('tabList').ontoggle = (e) => {
  if (e.newState === 'closed') $('tabList').replaceChildren()
}
$('tabList').onbeforetoggle = (e) => {
  if (e.newState !== 'open') return
  const menu = $('tabList'),
    r = $('moreTabs').getBoundingClientRect()
  menu.style.top = r.bottom + 'px'
  menu.style.right = innerWidth - r.right + 'px'
  menu.replaceChildren()
  tabElements().forEach((el, i) => {
    if (!el.hidden) return
    const t = tabs[i],
      item = document.createElement('button')
    item.innerHTML = el.querySelector('button')!.innerHTML
    item.title = el.title
    item.onclick = () => {
      menu.hidePopover()
      activate(t)
    }
    menu.append(item)
  })
}
function lineLabel(s: EditorState, from: number, to: number) {
  const a = s.doc.lineAt(from).number,
    b = s.doc.lineAt(to - 1).number
  return 'L' + a + (b === a ? '' : '–' + b)
}
function toolbar() {
  const { state: s, running, out, source } = current
  const r = range(s),
    pos = s.selection.main.head,
    line = s.doc.lineAt(pos)
  const busy = !!running,
    blocked = busy || !token || !!out?.Closed
  btn('run').disabled = blocked || !r
  btn('script').disabled = blocked || !s.doc.length
  $('scope').textContent = busy
    ? runStatus()
    : !r
      ? 'Run'
      : (s.selection.main.empty ? 'Run statement · ' : 'Run selection · ') +
        lineLabel(s, r.from, r.to)
  $('position').textContent = 'Ln ' + line.number + ', Col ' + (pos - line.from + 1)
  $('cancel').hidden = !busy
  btn('cancel').disabled = !!current.cancelling
  $('rollback').hidden = blocked || !['E', 'T'].includes(out?.Tx ?? '')
  $('commit').hidden = blocked || out?.Tx !== 'T'
  $('target').textContent =
    !token && current.profileID
      ? 'Disconnected'
      : out?.Closed
        ? 'Session lost'
        : out?.Tx === 'E'
          ? 'Transaction failed'
          : out?.Tx === 'T'
            ? 'Transaction open'
            : target
  $('source').textContent = source ? (source.doc === s.doc ? source.label : 'Earlier SQL') : ''
  $('source').hidden = !source
}
/** The query of a tab, if it can run again. Another session can lack settings and temporary tables that it used. */
function repeatable({ out, source, profileID }: Tab) {
  if (out!.Closed || out!.Results!.length !== 1 || out!.Tx !== 'I' || source!.token !== token)
    return
  const statements = engineOf(db.profile(profileID)).statements(source!.sql, true)
  return statements.length === 1 ? statements[0] : undefined
}
const isLimited = (tab: Tab, r: engine.Result) => r.Truncated || tab.pages.length > 1
function rerunHint(tab: Tab) {
  if (!token || tab.out?.Closed) return 'Reconnect and run the original query again.'
  if (tab.source?.token !== token) return 'The session changed. Run the original query again.'
  return 'Run the query by itself and outside a transaction.'
}
/** Says which rows are shown. */
function amount(r: engine.Result, start: number) {
  const noun = nounOf(r) + 's',
    count = r.Rows!.length
  if (!start || !count) return count + ' ' + noun
  return noun[0].toUpperCase() + noun.slice(1) + ` ${start + 1}–${start + count}`
}
function runStatus() {
  return current.cancelling ? 'Cancelling…' : 'Running…'
}
function renderResults() {
  toolbar()
  const { out, index, running, pages } = current
  const start = pages.at(-1)!
  const results = out?.Results ?? [],
    r = results[index]
  sets.replaceChildren(
    ...results.map((r, i) => new Option(i + 1 + ' · ' + (r.Tag || 'Statement'), String(i))),
  )
  sets.hidden = results.length < 2
  sets.selectedIndex = index
  btn('exportData').disabled = !r?.Columns!.length || !!running
  $('count').textContent =
    (running ? runStatus() + '  ' : '') +
    (out
      ? (r?.Columns!.length ? amount(r, start) + ' · ' : '') +
        out.Elapsed +
        ' ms' +
        (r?.Truncated ? ' · Preview limited' : '')
      : '')
  const limited = !!r && isLimited(current, r)
  const again = limited && repeatable(current)
  const previous = btn('previousPage'),
    next = btn('nextPage')
  $('paging').hidden = !limited
  $('rerun').hidden = !again
  previous.disabled = !!running || !again || pages.length < 2
  next.disabled = !!running || !again || !r.Truncated || !r.Rows!.length
  $('pageHint').textContent = again
    ? 'Runs the query again. Without a fixed order, rows can repeat or be missing.'
    : rerunHint(current)
  // The retained result can be scrolled far down or hidden altogether.
  $('pageError').textContent = out?.pageFailed
    ? `Couldn’t load the page. Still showing ${amount(r, start)}. ${out.Error}`
    : ''
  const html =
    (out?.Error && !out.pageFailed ? '<div role="alert" class="message error">' + h(out.Error) + '</div>' : '') +
    (r?.Columns!.length
      ? table(r, start, true)
      : r?.Tag
        ? '<div class="message">' + h(r.Tag) + '</div>'
        : out?.Error
          ? ''
          : '<div class="empty">' +
            (running
              ? 'Waiting for the database…'
              : token
                ? 'Run a statement to see results here.'
                : 'Choose a connection to start.') +
            '</div>')
  renderGrid(r, html)
}
const renderGrid = browse(() => ({
  result: current.out!.Results![current.index],
  query: (current.out!.Results!.length === 1 && current.source?.sql) || '',
  engine: engineOf(db.profile(current.profileID)),
}))
const limit = input('limit')
limit.onchange = () => {
  const rows = limit.value ? Math.trunc(limit.valueAsNumber) : 500
  const adjusted = String(Math.min(Number(limit.max), Math.max(1, rows)))
  if (limit.value !== adjusted) notify('Row limit adjusted to ' + adjusted)
  limit.value = adjusted
}
sets.onchange = () => {
  current.index = sets.selectedIndex
  renderResults()
}
$('source').onclick = () => {
  const src = current.source!
  if (src.doc !== current.state.doc || src.from === undefined) {
    show('Executed SQL', '<pre>' + h(src.sql) + '</pre>')
    return
  }
  editor.dispatch({
    selection: { anchor: src.from, head: src.from + src.sql.length },
    scrollIntoView: true,
  })
  editor.focus()
}
/** Shows a tab as running until work ends. Work gets the ID that cancels it. */
async function busy(tab: Tab, work: (run: string) => Promise<void>) {
  tab.running = String(++nextRun)
  renderTabs()
  renderResults()
  try {
    await work(tab.running)
  } finally {
    tab.running = undefined
    tab.cancelling = false
    renderTabs()
    if (tab === current) renderResults()
  }
}
async function execute(text: string, label: string, from?: number) {
  const tab = current
  if (!token || tab.running || tab.out?.Closed) return
  const doc = tab.state.doc
  const p = db.profile(tab.profileID)
  const connection = db.live.get(tab.profileID)!
  const statements = engineOf(p).statements(text, !!p?.Guard)
  await busy(tab, async (run) => {
    tab.out = await api.Run(token, tab.id, run, statements, Number(limit.value))
    tab.index = 0
    tab.pages = [0]
    if (tab.out.Error) showResults(true)
    tab.source = { doc, sql: text, from, label, token: connection.Token }
    tab.altered ||= engineOf(p).alters.test(text)
    // The object list has its own session, which sees a change only once it is committed.
    if (tab.altered && tab.out.Tx === 'I') {
      tab.altered = false
      reload(connection)
    }
  })
}
function runSelection() {
  const s = current.state,
    r = range(s)
  if (r) void execute(s.sliceDoc(r.from, r.to), lineLabel(s, r.from, r.to), r.from)
}
$('run').onclick = runSelection
$('script').onclick = () => {
  const profile = db.profile(current.profileID)
  if (!profile || !token) return
  const text = current.state.doc.toString()
  show(
    'Run entire script?',
    `${targetParagraph(profile)}
    <p class="${profile.Guard ? '' : 'danger'}">${profile.Guard ? 'Read-only' : 'Writes enabled'}</p><pre>` +
      h(text) +
      '</pre><button id="whole" class="primary push">Run script</button>',
  )
  $('whole').onclick = () => {
    modal.close()
    void execute(text, 'Script', 0)
  }
}
$('cancel').onclick = async () => {
  const tab = current, run = tab.running
  if (!run || tab.cancelling) return
  tab.cancelling = true
  toolbar()
  $('count').textContent = runStatus()
  try {
    await api.Cancel(token, tab.id, run)
  } catch (err) {
    if (tab.running === run) {
      tab.cancelling = false
      if (tab === current) renderResults()
    }
    throw err
  }
}
$('commit').onclick = () => execute('COMMIT', 'COMMIT')
$('rollback').onclick = () => execute('ROLLBACK', 'ROLLBACK')
/** Runs the query of the tab again and shows the last of the pages. */
async function turn(pages: number[]) {
  const tab = current,
    query = repeatable(tab)!,
    shown = tab.out!.Results
  await busy(tab, async (run) => {
    const out = await api.Page(token, tab.id, run, query, pages.at(-1)!, Number(limit.value))
    // Keep the rows on screen if the others could not be read.
    tab.out = out.Error ? { ...out, Results: shown, pageFailed: true } : out
    if (!out.Error) tab.pages = pages
  })
}
$('previousPage').onclick = () => turn(current.pages.slice(0, -1))
$('nextPage').onclick = () => {
  const { pages, out, index } = current
  return turn([...pages, pages.at(-1)! + out!.Results![index].Rows!.length])
}
/** Runs the query of a tab again and writes every row to a file. */
const exportAll = (tab: Tab, query: string, format: string) =>
  busy(tab, async (run) => {
    const summary = await api.ExportAll(token, tab.id, run, query, format)
    if (summary) show('Export', '<p>' + h(summary) + '</p>')
  })
$('exportData').onclick = () => {
  const tab = current
  const result = tab.out!.Results![tab.index]
  const limited = isLimited(tab, result)
  const documents = result.Documents
  const noun = nounOf(result) + 's'
  const query = repeatable(tab)
  const selected = Number($('copySelection').dataset.count)
  show(
    'Export results',
    (selected
      ? `<p id="exportScope" class="notice" role="status">${selected} selected. Export includes all ${result.Rows!.length} displayed ${noun}. To copy just the selection, use Copy ${countLabel(result, selected)} in Results.</p>`
      : '') +
    `<p>${result.Rows!.length} ${noun}` +
      (limited ? ' from a limited preview' : '') +
      (documents
        ? '. JSON Lines writes each document as Extended JSON on its own line.'
        : '. CSV treats NULL as empty and escapes formula prefixes. JSON Lines keeps NULL distinct and exports values as text.') +
      '</p>' +
      (!limited
        ? ''
        : query
          ? `<label class="row"><input type="checkbox" id="allRows" aria-describedby="allRowsNote">Export all ${noun}</label>
 <p class="note" id="allRowsNote">This runs the query again in read-only mode, without the row limit and the time limit. The data may have changed. A limit in the query itself still applies.</p>`
          : `<p class="note">Export all ${noun} is unavailable. ${rerunHint(tab)}</p>`) +
      '<div class="row">' +
      (documents ? '' : '<button id="csv" class="outline push">CSV</button>') +
      `<button id="jsonl" class="primary${documents ? ' push' : ''}">JSON Lines</button></div>`,
  )
  const allRows = input('allRows')
  if (selected && allRows) {
    const scope = $('exportScope')
    const displayed = scope.textContent
    allRows.onchange = () => {
      scope.textContent = allRows.checked
        ? 'Rilo will rerun the query and export every result. Your selection does not limit the export.'
        : displayed
    }
  }
  for (const fmt of documents ? ['jsonl'] : ['csv', 'jsonl'])
    $(fmt).onclick = async () => {
      const all = limited && query && allRows.checked
      notify('')
      modal.close()
      if (all) return exportAll(tab, query, fmt)
      const file = await api.Export(result, fmt)
      if (file) notify(`${countLabel(result, result.Rows!.length)} exported to ${file}`)
    }
}
async function activity(button: HTMLButtonElement) {
  const requested = token
  const out = await api.Activity(requested)
  // The dialog can be closed while it refreshes.
  if (token !== requested || !button.isConnected) return
  if (out.Error) throw Error(out.Error)
  show(
    'Activity · ' + $('database').textContent,
    '<div class="wideTable">' +
      table(out.Results![0]) +
      '</div><div class="row"><p>' +
      engineOf(db.profile(current.profileID)).activity +
      '</p><button id="reload" class="outline push">Refresh</button></div>',
  )
  const reload = btn('reload')
  reload.onclick = () => activity(reload)
  if (button.id === 'reload') reload.focus()
}
$('activity').onclick = () => activity(btn('activity'))
$('databaseInfo').onclick = async () => {
  const requested = token
  const sections = (await api.DatabaseInfo(requested))!
  if (token !== requested) return
  show(
    'Database info · ' + $('database').textContent,
    sections
      .map(({ Name, Result, Error }) => {
        const content = Error
          ? `<p class="note">${h(Error)}</p>`
          : Result.Rows?.length
            ? `<div class="wideTable">${table(Result)}</div>`
            : '<p class="note">None</p>'
        const note = Result.Truncated ? ` · first ${Result.Rows!.length}` : ''
        return `<section><h3>${h(Name)}${note}</h3>${content}</section>`
      })
      .join('') + `<p class="note">${engineOf(db.profile(current.profileID)).info}</p>`,
  )
}
$('guide').onclick = () => api.ShowGuide()
$('about').onclick = async () => {
  const version = await api.Version()
  show(
    'About Rilo',
    '<p>' +
      (version ? 'Version ' + h(version) : 'Development build') +
      ' · MIT License</p><div class="row"><button id="checkUpdate" class="outline">Check for updates</button><button id="download" class="primary" hidden>Open download page</button><span id="updateState" class="muted" role="status"></span></div><div class="row"><button id="repository" class="outline">Open GitHub page</button><button id="licenses" class="outline">Show licenses</button></div>',
  )
  const check = btn('checkUpdate'),
    state = $('updateState'),
    download = btn('download')
  check.onclick = async () => {
    check.disabled = true
    state.textContent = 'Checking…'
    try {
      const latest = await api.CheckUpdate()
      download.hidden = !latest
      state.textContent = latest ? 'Rilo ' + latest + ' is available.' : 'Rilo is up to date.'
    } catch (err) {
      state.textContent = reason(err)
    }
    check.disabled = false
  }
  download.onclick = () => api.OpenDownload()
  $('repository').onclick = () => api.OpenRepository()
  $('licenses').onclick = () => api.ShowLicenses()
}
window.addEventListener(
  'keydown',
  (e) => {
    if (!modal.open && token && (e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'p') {
      e.preventDefault()
      input('filter').focus()
      input('filter').select()
    }
  },
  true,
)
function focusProfile(id: string) {
  const tab = recent.get(id) || tabs.find((t) => t.profileID === id)
  if (tab) activate(tab)
  else {
    newTab(engineOf(db.profile(id)).starter, '', false, id)
    void offerClosed(id)
  }
}
/** Lists the closed tabs of a database that was opened without any tab. */
async function offerClosed(id: string) {
  const closed = await api.ClosedDrafts()
  const own = closed.Drafts!.some((d) => d.ProfileID === id)
  if (own && current.profileID === id && !modal.open) showClosed(closed)
}

function profileChanged(id: string, retargeted = false) {
  for (const t of tabs) {
    if (t.profileID !== id) continue
    // Rows from another database must not appear under the new target.
    if (retargeted) t.source = undefined
    if (retargeted || t.out?.Closed) t.out = undefined
  }
  if (current?.profileID === id) {
    selectDatabase()
    renderResults()
  }
  renderTabs()
}
const db = connections(focusProfile, profileChanged)
function selectDatabase() {
  const id = current.profileID
  const c = db.live.get(id)
  const p = db.profile(id)
  const engine = engineOf(p)
  const next = c?.Token || ''
  if (token !== next || !current.profileID) {
    token = next
    catalog(c, p?.Guard ?? true, engine, (sql, title, run) => {
      if (token === next) newTab(sql, title, run)
    })
  }
  db.select(id)
  target = p ? endpointOf(p) : ''
  $('target').title = p ? targetOf(p) : ''
  $('alias').textContent = p ? shortName(p) : 'Connect'
  $('database').hidden = !p?.Alias
  $('database').textContent = p ? databaseOf(p) : ''
  $('environment').textContent = p?.Environment.toUpperCase() || ''
  $('environment').className = 'tag ' + (p?.Environment.toLowerCase() || '')
  $('environment').hidden = !p?.Environment
  btn('databaseInfo').disabled = !c
  btn('activity').disabled = !c || !engine.activity
  btn('reconnect').hidden = !p || !!c
  $('guard').classList.toggle('danger', !!c && !p?.Guard)
  $('guard').innerHTML = !c ? '' : p?.Guard ? icon('lock') + 'Read-only' : 'Writes enabled'
  $('status').textContent =
    c && p
      ? `${engine.name} ${c.Info.Version} · ` +
        (engine.file
          ? p.Database
          : p.Host + ':' + p.Port + (p.TLS ? ' · TLS verified' : ' · Unencrypted'))
      : 'Disconnected'
  $('dot').className = c ? 'dot' : 'dot off'
}
$('settings').onclick = () => settings(tabs, db.picker)
async function restore() {
  activate(createTab('', ''))
  const [, saved] = await Promise.all([db.ready, api.Drafts()])
  for (const draft of saved.Drafts!) {
    tabs.push(createTab(draft.ProfileID, draft.SQL, draft.Title, draft.ID))
  }
  if (tabs.length) activate(tabs[0])
  if (saved.Unreadable!.length)
    show(
      'Some SQL drafts could not be opened',
      '<p>The files are still in your autosave folder. Close any program using them, then restart Rilo.</p><pre>' +
        h(saved.Unreadable!.join('\n')) +
        '</pre>',
    )
}
void restore()
