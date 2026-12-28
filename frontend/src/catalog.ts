import * as api from './api'
import type { app, engine } from './api'
import type { SQLDialect } from '@codemirror/lang-sql'
import { kindOf, quote, relations } from './complete'
import type { Source } from './complete'
import { $, btn, input, icon, escape as h, modal, show } from './ui'

const filter = input('filter'),
  tree = $('tree'),
  actions = $('actions'),
  split = $('split')

const catalogs = new WeakMap<app.Connection, Promise<engine.Relation[] | null>>()
let shown: { connection?: app.Connection; refresh: (again?: unknown) => Promise<void> }

/** Reloads the object list after a schema change. A list that is not shown loads when it is. */
export function reload(connection: app.Connection) {
  // The query itself succeeded, so a failure here only leaves the previous list.
  if (shown.connection === connection) void shown.refresh(true).catch(() => {})
  else catalogs.delete(connection)
}

/** Suggests the live connection's tables at the cursor, once its object list has loaded. */
export const suggest =
  (live: () => app.Connection | undefined, dialect: SQLDialect): Source =>
  async (context) => {
    const connection = live()
    const items = connection && (await catalogs.get(connection)?.catch(() => null))
    return items ? relations(items, connection.Info.Schema, dialect)(context) : null
  }

export function catalog(
  connection: app.Connection | undefined,
  guard: boolean,
  clickhouse: boolean,
  newTab: (sql: string, title: string, run?: boolean) => void,
) {
  actions.hidePopover()
  const token = connection?.Token || ''
  const qualified = (o: engine.Relation) =>
    quote(o.Schema, clickhouse) + '.' + quote(o.Name, clickhouse)
  let items: engine.Relation[] = []
  const expanded = new Set([connection?.Info.Schema || ''])
  let selected: engine.Relation | undefined
  filter.value = ''
  filter.disabled = btn('toggle').disabled = btn('refresh').disabled = !token
  function draw() {
    const search = filter.value.toLowerCase().trim()
    const groups = new Map<string, engine.Relation[]>()
    for (const o of items) {
      if (!(o.Schema + '.' + o.Name).toLowerCase().includes(search)) continue
      if (!groups.has(o.Schema)) groups.set(o.Schema, [])
      if (o.Kind) groups.get(o.Schema)!.push(o)
    }
    tree.replaceChildren()
    if (!groups.size)
      tree.innerHTML =
        '<div class="empty">' +
        (token ? 'No matching objects' : 'Connect to browse schemas.') +
        '</div>'
    for (const [name, objects] of groups) {
      const open = expanded.has(name) || !!search
      const head = document.createElement('button')
      head.className = 'schema'
      head.setAttribute('aria-expanded', String(open))
      head.innerHTML =
        icon(open ? 'down' : 'right') + h(name) + '<small>' + objects.length + '</small>'
      head.onclick = () => {
        if (open) expanded.delete(name)
        else expanded.add(name)
        filter.value = ''
        draw()
      }
      tree.append(head)
      if (!open) continue
      for (const o of objects) {
        const type = o.Kind === 'v' ? 'V' : o.Kind === 'm' ? 'MV' : ''
        const row = document.createElement('div')
        row.className = 'item'
        row.innerHTML = `<button class="object ${type}">${icon(type || 'table')}<span>${h(o.Name)}</span><small>${type}</small></button><button class="more" aria-label="Actions for ${h(o.Name)}">•••</button>`
        const [el, more] = row.querySelectorAll('button')
        el.title = qualified(o)
        el.setAttribute('aria-label', o.Name + ', ' + kindOf(o))
        row.setAttribute('aria-current', String(selected === o))
        function select() {
          tree.querySelector('[aria-current=true]')?.removeAttribute('aria-current')
          selected = o
          row.setAttribute('aria-current', 'true')
        }
        function menu() {
          select()
          $('objectName').textContent = o.Name
          btn('importData').disabled = guard || !['r', 'p'].includes(o.Kind)
          const r = more.getBoundingClientRect()
          actions.style.left = Math.min(innerWidth - 220, r.right) + 'px'
          actions.showPopover()
          actions.style.top = Math.min(innerHeight - actions.offsetHeight - 10, r.top) + 'px'
          btn('preview').focus()
        }
        el.onclick = select
        el.ondblclick = () => preview(o)
        el.onkeydown = (e) => {
          if (e.shiftKey && e.key === 'F10') {
            e.preventDefault()
            menu()
          } else if (e.key === 'Enter') {
            e.preventDefault()
            preview(o)
          }
        }
        more.onclick = menu
        row.oncontextmenu = (e) => {
          e.preventDefault()
          menu()
        }
        tree.append(row)
      }
    }
  }
  function preview(o: engine.Relation) {
    actions.hidePopover()
    newTab('SELECT * FROM ' + qualified(o) + ' LIMIT 50;', o.Name, true)
  }
  filter.oninput = draw
  filter.onkeydown = (e) => {
    if (e.key === 'Enter' || e.key === 'ArrowDown') {
      e.preventDefault()
      tree.querySelector<HTMLButtonElement>('.object')?.focus()
    }
  }
  $('toggle').onclick = () => {
    if (expanded.size) expanded.clear()
    else items.forEach((o) => expanded.add(o.Schema))
    filter.value = ''
    draw()
  }
  async function refresh(again?: unknown) {
    if (!connection) return
    btn('refresh').disabled = true
    const last = catalogs.get(connection)
    const request = last && !again ? last : api.Catalog(token)
    catalogs.set(connection, request)
    // A newer request can start while this one waits.
    const latest = () => catalogs.get(connection) === request
    try {
      const list = await request
      if (!latest()) return
      items = list ?? []
      if ($('refresh').onclick === refresh) draw()
    } catch (error) {
      if (latest()) {
        // Keep suggesting from the list on screen.
        if (items.length) catalogs.set(connection, Promise.resolve(items))
        else catalogs.delete(connection)
      }
      if ($('refresh').onclick === refresh) throw error
    } finally {
      if ($('refresh').onclick === refresh) btn('refresh').disabled = false
    }
  }
  $('refresh').onclick = refresh
  shown = { connection, refresh }
  $('preview').onclick = () => preview(selected!)
  $('importData').onclick = async () => {
    actions.hidePopover()
    const result = await api.ImportCSV(token, selected!)
    if (result) show('CSV import', '<p>' + h(result) + '</p>')
  }
  async function inspect() {
    actions.hidePopover()
    const o = selected!
    return { o, name: qualified(o), d: await api.Details(token, o) }
  }
  $('details').onclick = async () => {
    const { name, d } = await inspect()
    show(
      name,
      [
        ['Columns', d.Columns],
        ['Constraints', d.Constraints],
        ['Indexes', d.Indexes],
      ]
        .map(
          ([label, lines]) =>
            '<h3>' + label + '</h3><pre>' + h((lines as string[]).join('\n') || 'None') + '</pre>',
        )
        .join(''),
    )
  }
  $('context').onclick = async () => {
    const { name, d } = await inspect()
    const text = name + ' (\n  ' + d.Fields!.join(',\n  ') + '\n)'
    show(
      'Copy schema',
      '<p>Review object names and types before sharing.</p><pre>' +
        h(text) +
        '</pre><button id="copy" class="primary push">Copy</button>',
    )
    $('copy').onclick = async () => {
      await api.Copy(text)
      modal.close()
    }
  }
  $('generate').onclick = async () => {
    const { o, name, d } = await inspect()
    const queries = new Map([['SELECT', 'SELECT * FROM ' + name + ' LIMIT 50;']])
    if (d.DDL) queries.set('DDL', d.DDL)
    if (['r', 'p'].includes(o.Kind) && d.Names?.length) {
      queries.set(
        'INSERT',
        `INSERT INTO ${name} (${d.Names.join(', ')})\nVALUES (${d.Names.map((_, i) => '$' + (i + 1)).join(', ')});`,
      )
      // In SQLite, false can be the name of a column.
      queries.set(
        'UPDATE',
        `${clickhouse ? `ALTER TABLE ${name}\nUPDATE` : `UPDATE ${name}\nSET`} ${d.Names.map((n, i) => n + ' = $' + (i + 1)).join(',\n    ')}\nWHERE 1 = 0;`,
      )
      queries.set('DELETE', 'DELETE FROM ' + name + '\nWHERE 1 = 0;')
    }
    show(
      'Generate SQL',
      '<p>Open a draft in a new tab. Replace parameters and review predicates before running.</p><div class="list">' +
        Array.from(queries.keys(), (q) => '<button class="outline">' + q + '</button>').join('') +
        '</div>',
    )
    document.querySelectorAll<HTMLButtonElement>('#body .list button').forEach(
      (b) =>
        (b.onclick = () => {
          modal.close()
          newTab(queries.get(b.innerText)!, o.Name)
        }),
    )
  }
  draw()
  if (token) void refresh()
}
function resize(x: number) {
  const width = Math.min(350, Math.max(198, x))
  document.documentElement.style.setProperty('--side', width + 'px')
  split.setAttribute('aria-valuenow', String(width))
}
split.onpointerdown = (e) => split.setPointerCapture(e.pointerId)
split.onpointermove = (e) => {
  if (split.hasPointerCapture(e.pointerId)) resize(e.clientX)
}
split.onkeydown = (e) => {
  if (['ArrowLeft', 'ArrowRight'].includes(e.key))
    resize(Number(split.getAttribute('aria-valuenow')) + (e.key === 'ArrowLeft' ? -10 : 10))
}
