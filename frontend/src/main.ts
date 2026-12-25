import { basicSetup } from 'codemirror'
import { HighlightStyle, syntaxHighlighting } from '@codemirror/language'
import { tags } from '@lezer/highlight'
import { PostgreSQL, sql } from '@codemirror/lang-sql'
import { EditorState, Prec } from '@codemirror/state'
import { EditorView, keymap, Decoration, placeholder } from '@codemirror/view'
import * as api from '../wailsjs/go/app/App'
import type { postgres } from '../wailsjs/go/models'
import { $, btn, input, icon, escape as h, modal, show } from './ui'
import { scope } from './scope'
import { connections } from './connections'
import { catalog } from './catalog'
import { table } from './results'

interface Tab {
  id: string
  title: string
  state: EditorState
  running?: string
  out?: postgres.Outcome
  source?: { doc: EditorState['doc']; sql: string; from?: number; label: string }
  index: number
}
let token = '',
  target = '',
  serial = 0
let nextRun = 0
let current: Tab
let tabs: Tab[] = []
const sets = $('sets') as HTMLSelectElement
const editor = new EditorView({ parent: $('editor') })

// States are immutable. The decorations and toolbar share one scan of the document.
const ranges = new WeakMap<EditorState, ReturnType<typeof scope>>()
function range(s: EditorState) {
  if (s.selection.ranges.length !== 1) return null
  let r = ranges.get(s)
  if (r === undefined) {
    const { from, to } = s.selection.main
    ranges.set(s, (r = scope(s.doc.toString(), from, to)))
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
      { tag: tags.invalid, textDecoration: 'underline wavy #a5313e' },
    ]),
  ),
  sql({ dialect: PostgreSQL }),
  placeholder('Write SQL here…'),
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
      toolbar()
    }
  }),
]

function newTab(doc = '', title = '', run = false) {
  const id = String(++serial)
  const state = EditorState.create({
    doc,
    extensions: [extensions, EditorState.readOnly.of(!token)],
  })
  const tab = { id, title: title || 'Query ' + id, state, index: 0 }
  tabs.push(tab)
  activate(tab)
  if (run) runSelection()
}
function activate(tab: Tab) {
  current = tab
  editor.setState(tab.state)
  renderTabs()
  renderResults()
  if (token) editor.focus()
}
async function closeTab(t: Tab, confirmed = false) {
  if (t.running) return
  if (!confirmed && (t.state.doc.length || t.out?.Tx === 'T' || t.out?.Tx === 'E')) {
    show(
      'Close ' + t.title + '?',
      '<p>The SQL text and results will be discarded. Open transactions in this tab will roll back.</p><button class="push danger outline" id="discard">Discard and close</button>',
    )
    $('discard').onclick = () => closeTab(t, true)
    return
  }
  await api.CloseTab(token, t.id, confirmed)
  modal.close()
  tabs = tabs.filter((tab) => tab !== t)
  if (!tabs.length) newTab()
  else if (t === current) activate(tabs[tabs.length - 1])
  else renderTabs()
}
function renderTabs() {
  $('tabs').replaceChildren()
  if (!token) return
  for (const t of tabs) {
    const tab = document.createElement('div')
    tab.className = 'row tab' + (current === t ? ' active' : '')
    tab.innerHTML =
      '<button>' +
      icon('code') +
      ' ' +
      h(t.title) +
      (t.running ? ' …' : t.out?.Tx === 'T' ? ' · TX' : t.out?.Tx === 'E' ? ' · Failed' : '') +
      '</button><button class="close" aria-label="Close tab">' +
      icon('x') +
      '</button>'
    const [open, close] = tab.querySelectorAll('button')
    open.onclick = () => activate(t)
    close.disabled = !!t.running
    close.onclick = () => closeTab(t)
    $('tabs').append(tab)
  }
  const add = document.createElement('button')
  add.setAttribute('aria-label', 'New query')
  add.innerHTML = icon('plus')
  add.onclick = () => newTab()
  $('tabs').append(add)
  document.querySelector('.tab.active')?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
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
    ? 'Running…'
    : !r
      ? 'Run'
      : (s.selection.main.empty ? 'Run statement · ' : 'Run selection · ') +
        lineLabel(s, r.from, r.to)
  $('position').textContent = 'Ln ' + line.number + ', Col ' + (pos - line.from + 1)
  $('cancel').hidden = !busy
  $('rollback').hidden = blocked || !['E', 'T'].includes(out?.Tx ?? '')
  $('commit').hidden = blocked || out?.Tx !== 'T'
  $('target').textContent = out?.Closed
    ? 'Session lost'
    : out?.Tx === 'E'
      ? 'Transaction failed'
      : out?.Tx === 'T'
        ? 'Transaction open'
        : target
  $('source').textContent = source ? (source.doc === s.doc ? source.label : 'Earlier SQL') : ''
  $('source').hidden = !source
}
function renderResults() {
  toolbar()
  const { out, index, running } = current
  const results = out?.Results ?? [],
    r = results[index]
  sets.replaceChildren(
    ...results.map((r, i) => new Option(i + 1 + ' · ' + (r.Tag || 'Statement'), String(i))),
  )
  sets.hidden = results.length < 2
  sets.selectedIndex = index
  btn('exportData').disabled = !r?.Columns.length || !!running
  $('count').textContent =
    (running ? 'Running…  ' : '') +
    (out
      ? (r?.Columns.length ? r.Rows.length + ' rows · ' : '') +
        out.Elapsed +
        ' ms' +
        (r?.Truncated ? ' · Preview limited' : '')
      : '')
  const grid = $('grid')
  grid.innerHTML =
    (out?.Error ? '<div role="alert" class="message error">' + h(out.Error) + '</div>' : '') +
    (r?.Columns.length
      ? table(r)
      : r?.Tag
        ? '<div class="message">' + h(r.Tag) + '</div>'
        : out?.Error
          ? ''
          : '<div class="empty">' +
            (running
              ? 'Waiting for PostgreSQL…'
              : token
                ? 'Run a statement to see results here.'
                : 'Choose a connection to start.') +
            '</div>')
  grid.scrollTop = grid.scrollLeft = 0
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
async function execute(text: string, label: string, from?: number) {
  const tab = current
  if (!token || tab.running || tab.out?.Closed) return
  const doc = tab.state.doc
  tab.running = String(++nextRun)
  renderTabs()
  renderResults()
  try {
    tab.out = await api.Run(token, tab.id, tab.running, text)
    tab.index = 0
    tab.source = { doc, sql: text, from, label }
  } finally {
    tab.running = undefined
    renderTabs()
    if (tab === current) renderResults()
  }
}
function runSelection() {
  const s = current.state,
    r = range(s)
  if (r) void execute(s.sliceDoc(r.from, r.to), lineLabel(s, r.from, r.to), r.from)
}
$('run').onclick = runSelection
$('script').onclick = () => {
  const text = current.state.doc.toString()
  show(
    'Run entire script?',
    '<p class="target">' +
      h(target) +
      '</p><pre>' +
      h(text) +
      '</pre><button id="whole" class="primary push">Run script</button>',
  )
  $('whole').onclick = () => {
    modal.close()
    void execute(text, 'Script', 0)
  }
}
$('cancel').onclick = () => api.Cancel(token, current.id, current.running!)
$('commit').onclick = () => execute('COMMIT', 'COMMIT')
$('rollback').onclick = () => execute('ROLLBACK', 'ROLLBACK')
$('exportData').onclick = () => {
  const result = current.out!.Results[current.index]
  show(
    'Export loaded rows',
    '<p>' +
      result.Rows.length +
      ' rows' +
      (result.Truncated ? ' from a limited preview' : '') +
      '. CSV treats NULL as empty and escapes formula prefixes. JSON Lines keeps NULL distinct and exports values as text.</p><div class="row"><button id="csv" class="outline push">CSV</button><button id="jsonl" class="primary">JSON Lines</button></div>',
  )
  for (const fmt of ['csv', 'jsonl'])
    $(fmt).onclick = async () => {
      modal.close()
      await api.Export(result, fmt)
    }
}
$('activity').onclick = async () => {
  const out = await api.Activity(token)
  if (out.Error) throw Error(out.Error)
  show(
    'Activity · ' + $('database').textContent,
    '<div class="wideTable">' +
      table(out.Results[0]) +
      '</div><p>Current client sessions visible to your role. Rilo uses a separate session for metadata.</p>',
  )
}
$('guide').onclick = () => api.ShowGuide()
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
function reset() {
  token = target = ''
  tabs = []
  serial = 0
  $('alias').textContent = 'Connect'
  $('status').textContent = 'Disconnected'
  $('database').textContent = $('guard').textContent = ''
  $('environment').hidden = btn('activity').disabled = true
  $('dot').className = 'dot off'
  catalog('', '', true, newTab)
  newTab()
}
const picker = connections((p, c) => {
  token = c.Token
  tabs = []
  serial = 0
  target = p.Username + ' @ ' + p.Alias + ' / ' + p.Database
  $('alias').textContent = p.Alias
  $('database').textContent = p.Database
  $('environment').textContent = p.Environment.toUpperCase()
  $('environment').className = 'tag ' + p.Environment.toLowerCase()
  $('environment').hidden = btn('activity').disabled = false
  $('guard').innerHTML = p.Guard ? icon('lock') + 'Write guard' : 'Writes enabled'
  $('status').textContent =
    'PostgreSQL ' +
    c.Info.Version +
    ' · ' +
    p.Host +
    ':' +
    p.Port +
    (p.TLS ? ' · TLS verified' : ' · Local plaintext')
  $('dot').className = 'dot'
  newTab('SELECT current_database(), current_user;')
  catalog(token, c.Info.Schema, p.Guard, newTab)
}, reset)
reset()
void picker()
