import * as api from '../wailsjs/go/app/App'
import type { app, postgres } from '../wailsjs/go/models'
import { ClipboardSetText } from '../wailsjs/runtime/runtime'
import { $, btn, input, icon, escape as h, modal, show } from './ui'

const filter = input('filter'),
  tree = $('tree'),
  actions = $('actions'),
  split = $('split')
const quote = (name: string) => '"' + name.replaceAll('"', '""') + '"'
const qualified = (o: postgres.Relation) => quote(o.Schema) + '.' + quote(o.Name)

const catalogs = new WeakMap<app.Connection, Promise<postgres.Relation[]>>()

export function catalog(
  connection: app.Connection | undefined,
  guard: boolean,
  newTab: (sql: string, title: string, run?: boolean) => void,
) {
  actions.hidePopover()
  const token = connection?.Token || ''
  let items: postgres.Relation[] = []
  const expanded = new Set([connection?.Info.Schema || ''])
  let selected: postgres.Relation | undefined
  filter.value = ''
  filter.disabled = btn('toggle').disabled = btn('refresh').disabled = !token
  function draw() {
    const search = filter.value.toLowerCase().trim()
    const groups = new Map<string, postgres.Relation[]>()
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
        el.setAttribute(
          'aria-label',
          o.Name + ', ' + (type === 'V' ? 'view' : type === 'MV' ? 'materialized view' : 'table'),
        )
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
  function preview(o: postgres.Relation) {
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
  async function refresh(event?: MouseEvent) {
    if (!connection) return
    btn('refresh').disabled = true
    const request = (!event && catalogs.get(connection)) || api.Catalog(token)
    catalogs.set(connection, request)
    try {
      items = (await request) ?? []
      if ($('refresh').onclick === refresh) draw()
    } catch (error) {
      catalogs.delete(connection)
      if ($('refresh').onclick === refresh) throw error
    } finally {
      if ($('refresh').onclick === refresh) btn('refresh').disabled = false
    }
  }
  $('refresh').onclick = refresh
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
    const text = name + ' (\n  ' + d.Fields.join(',\n  ') + '\n)'
    show(
      'Copy schema',
      '<p>Review object names and types before sharing.</p><pre>' +
        h(text) +
        '</pre><button id="copy" class="primary push">Copy</button>',
    )
    $('copy').onclick = async () => {
      if (!(await ClipboardSetText(text))) throw Error('Clipboard unavailable')
      modal.close()
    }
  }
  $('generate').onclick = async () => {
    const { o, name, d } = await inspect()
    const queries = new Map([['SELECT', 'SELECT * FROM ' + name + ' LIMIT 50;']])
    if (d.DDL) queries.set('DDL', d.DDL)
    if (['r', 'p'].includes(o.Kind) && d.Names.length) {
      queries.set(
        'INSERT',
        `INSERT INTO ${name} (${d.Names.join(', ')})\nVALUES (${d.Names.map((_, i) => '$' + (i + 1)).join(', ')});`,
      )
      queries.set(
        'UPDATE',
        `UPDATE ${name}\nSET ${d.Names.map((n, i) => n + ' = $' + (i + 1)).join(',\n    ')}\nWHERE false;`,
      )
      queries.set('DELETE', 'DELETE FROM ' + name + '\nWHERE false;')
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
