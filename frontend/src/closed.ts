import * as api from './api'
import type { app } from './api'
import { $, escape as h, input, show } from './ui'

interface Options {
  /** The connection whose tabs come first. */
  profileID: string
  nameOf: (profileID: string) => string
  reopen: (draft: app.Draft) => unknown
}

const firstLine = (sql: string) => sql.trim().split('\n', 1)[0].slice(0, 200)

const time = new Intl.DateTimeFormat([], { dateStyle: 'medium', timeStyle: 'short' })

/** Lists the closed tabs of all connections, to open or delete them. */
export function closedTabs(
  { Drafts, Unreadable }: app.SavedDrafts,
  { profileID, nameOf, reopen }: Options,
) {
  let closed = Drafts!
  show(
    'Closed tabs',
    '<input id="findClosed" type="search" placeholder="Find by name or SQL…" aria-label="Find closed tab" /><div id="closedList"></div>' +
      (Unreadable!.length
        ? `<p class="note">These files could not be read:</p><pre>${h(Unreadable!.join('\n'))}</pre>`
        : ''),
  )
  function row(d: app.Draft) {
    const el = document.createElement('div')
    el.className = 'row'
    const line = firstLine(d.SQL)
    const about = [
      d.ProfileID === profileID ? '' : nameOf(d.ProfileID),
      time.format(d.Closed),
      d.Title && line,
    ]
    el.innerHTML = `<button><b>${h(d.Title || line)}</b><small>${h(about.filter(Boolean).join(' · '))}</small></button><button class="danger" aria-label="Delete ${h(d.Title || line)}">Delete</button>`
    const [open, remove] = el.querySelectorAll('button')
    open.title = d.SQL.slice(0, 1000)
    open.onclick = () => reopen(d)
    remove.onclick = async () => {
      // There is no way back, so the first click only asks.
      if (remove.textContent === 'Delete') {
        remove.textContent = 'Delete forever'
        return
      }
      await api.DeleteClosedDraft(d.ID, d.ProfileID)
      closed = closed.filter((other) => other !== d)
      draw()
      input('findClosed').focus()
    }
    remove.onblur = () => (remove.textContent = 'Delete')
    return el
  }
  function draw() {
    const search = input('findClosed').value.toLowerCase().trim()
    const found = closed.filter((d) =>
      [d.Title, d.SQL, nameOf(d.ProfileID)].some((text) => text.toLowerCase().includes(search)),
    )
    const own = found.filter((d) => d.ProfileID === profileID)
    const others = found.filter((d) => d.ProfileID !== profileID)
    const list = $('closedList')
    list.replaceChildren()
    if (!found.length)
      list.innerHTML = `<p>${closed.length ? 'No matching tabs' : 'Tabs with SQL appear here after you close them.'}</p>`
    for (const [label, items] of [
      [nameOf(profileID), own],
      [profileID ? 'Other connections' : '', others],
    ] as const) {
      if (!items.length) continue
      if (label) list.append(Object.assign(document.createElement('h3'), { textContent: label }))
      const group = document.createElement('div')
      group.className = 'list'
      group.append(...items.map(row))
      list.append(group)
    }
  }
  input('findClosed').oninput = draw
  draw()
}
