import * as api from './api'
import type { app, engine } from './api'
import { definitions, kindOf } from './complete'
import type { Source } from './complete'
import type { Engine } from './engines'
import { $, btn, copyWithRetry, input, icon, escape as h, modal, openMenu, show } from './ui'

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
  (live: () => app.Connection | undefined, engine: Engine): Source =>
  async (context) => {
    const connection = live()
    const items = connection && (await catalogs.get(connection)?.catch(() => null))
    return items ? engine.suggest(items, connection.Info.Schema)(context) : null
  }

export function catalog(
  connection: app.Connection | undefined,
  guard: boolean,
  { qualified, preview: previewOf, drafts, generate, headings, listed, keys }: Engine,
  newTab: (sql: string, title: string, run?: boolean) => void,
) {
  actions.hidePopover()
  const token = connection?.Token || ''
  $('generate').textContent = generate + '…'
  let items: engine.Relation[] = []
  const expanded = new Set([connection?.Info.Schema || ''])
  let selected: engine.Relation | undefined
  filter.value = ''
  filter.disabled = btn('toggle').disabled = btn('refresh').disabled = !token
  // The name of a function includes its arguments, so it cannot be quoted as one name.
  const defined = (o: engine.Relation) => o.Kind in definitions
  const titleOf = (o: engine.Relation) => (defined(o) ? o.Schema + '.' + o.Name : qualified(o))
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
    if (listed && items.length >= listed[0])
      tree.innerHTML = '<div class="empty">' + listed[1] + '</div>'
    /** Adds a heading with its objects and returns whether it is open. */
    function group(key: string, label: string, objects: engine.Relation[], style = 'schema') {
      const open = expanded.has(key) || !!search
      const head = document.createElement('button')
      head.className = style
      head.setAttribute('aria-expanded', String(open))
      head.innerHTML =
        icon(open ? 'down' : 'right') + h(label) + '<small>' + objects.length + '</small>'
      head.onclick = () => {
        if (open) expanded.delete(key)
        else expanded.add(key)
        filter.value = ''
        draw()
      }
      tree.append(head)
      if (!open) return false
      for (const o of objects) {
        const type = o.Kind === 'v' ? 'V' : o.Kind === 'm' ? 'MV' : ''
        const row = document.createElement('div')
        row.className = defined(o) ? 'item nested' : 'item'
        row.innerHTML = `<button class="object ${type}">${icon(type || (defined(o) ? 'code' : keys ? 'key' : 'table'))}<span>${h(o.Name)}</span><small>${keys ? h(o.Kind) : type}</small></button><button class="more" aria-label="Actions for ${h(o.Name)}">•••</button>`
        const [el, more] = row.querySelectorAll('button')
        el.title = titleOf(o)
        el.setAttribute('aria-label', o.Name + ', ' + kindOf(o))
        row.setAttribute('aria-current', String(selected === o))
        function select() {
          tree.querySelector('[aria-current=true]')?.removeAttribute('aria-current')
          selected = o
          row.setAttribute('aria-current', 'true')
        }
        function menu(e: Event) {
          select()
          $('objectName').textContent = o.Name
          btn('importData').disabled = guard || !['r', 'p'].includes(o.Kind)
          for (const id of ['preview', 'generate', 'context', 'importData'])
            $(id).hidden = defined(o)
          const { right, top } = more.getBoundingClientRect()
          openMenu(actions, e, { clientX: right, clientY: top })
        }
        const open = () => {
          select()
          if (defined(o)) void details()
          else preview(o)
        }
        el.onclick = select
        el.ondblclick = open
        el.onkeydown = (e) => {
          if (e.shiftKey && e.key === 'F10') menu(e)
          else if (e.key === 'Enter') {
            e.preventDefault()
            open()
          }
        }
        more.onclick = row.oncontextmenu = menu
        tree.append(row)
      }
      return true
    }
    for (const [name, objects] of groups) {
      if (
        !group(
          name,
          name,
          objects.filter((o) => !defined(o)),
        )
      )
        continue
      for (const [kind, label] of Object.entries(definitions)) {
        const list = objects.filter((o) => o.Kind === kind)
        if (list.length) group(name + '\0' + kind, label, list, 'schema kind')
      }
    }
  }
  function preview(o: engine.Relation) {
    newTab(previewOf(o), o.Name, true)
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
    const result = await api.ImportCSV(token, selected!)
    if (result) show('CSV import', '<p>' + h(result) + '</p>')
  }
  async function inspect() {
    const o = selected!
    return { o, name: titleOf(o), d: await api.Details(token, o) }
  }
  async function details() {
    const { o, name, d } = await inspect()
    if (defined(o)) {
      show(
        name,
        `<pre class="value">${h(d.DDL)}</pre><button id="openDefinition" class="primary push">Open in new tab</button>`,
      )
      $('openDefinition').onclick = () => {
        modal.close()
        newTab(d.DDL, o.Name)
      }
      return
    }
    show(
      name,
      [
        [headings?.Columns ?? 'Columns', d.Columns],
        [headings?.Constraints ?? 'Constraints', d.Constraints],
        [headings?.Indexes ?? 'Indexes', d.Indexes],
        ...(d.Triggers ? [['Triggers', d.Triggers]] : []),
      ]
        .filter(([label]) => label)
        .map(
          ([label, lines]) =>
            `<h3>${label}</h3><pre>${h((lines as string[] | null)?.join('\n') || 'None')}</pre>`,
        )
        .join(''),
    )
  }
  $('details').onclick = details
  $('context').onclick = async () => {
    const { name, d } = await inspect()
    const text = name + ' (\n  ' + d.Fields!.join(',\n  ') + '\n)'
    show(
      'Copy schema',
      '<p>Review object names and types before sharing.</p><pre>' +
        h(text) +
        '</pre><button id="copy" class="primary push">Copy</button>',
    )
    $('copy').onclick = () => copyWithRetry(() => api.Copy(text), 'schema', btn('copy'))
  }
  $('generate').onclick = async () => {
    const { o, d } = await inspect()
    const queries = drafts(o, d)
    show(
      generate,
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
