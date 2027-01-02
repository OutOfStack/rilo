import type { engine } from './api'
import * as api from './api'
import { isNumeric } from './engines'
import type { Engine } from './engines'
import { $, escape as h, btn, copyWithRetry, openMenu, show, showResults } from './ui'

/** What one line of a result is called. */
export const nounOf = (r: engine.Result) => (r.Documents ? 'document' : 'row')

export const countLabel = (r: engine.Result, n: number) => `${n} ${nounOf(r)}${n === 1 ? '' : 's'}`

/** Builds the grid. Its first row has the number after start. */
export function table(r: engine.Result, start = 0, selectable = false) {
  const numeric = r.Columns!.map((c) => isNumeric(c.Type))
  const cell = r.Documents ? () => 'document' : (i: number) => (numeric[i] ? 'numeric' : '')
  const headers = r
    .Columns!.map(
      (c, i) => '<th class="' + cell(i) + '">' + h(c.Name) + '<span>' + h(c.Type) + '</span></th>',
    )
    .join('')
  const rows = r
    .Rows!.map(
      (row, n) =>
        '<tr><td>' +
        (start + n + 1) +
        '</td>' +
        row!
          .map((v, i) =>
            v === null
              ? '<td class="null">NULL</td>'
              : '<td class="' + cell(i) + '">' + h(v) + '</td>',
          )
          .join('') +
        '</tr>',
    )
    .join('')
  const all = 'Select all displayed ' + nounOf(r) + 's'
  const shortcut = /Mac/.test(navigator.platform) ? '⌘ A' : 'Ctrl+A'
  const corner = selectable && rows
    ? `<button aria-label="${all}" aria-pressed="false" aria-keyshortcuts="Control+A Meta+A" title="${all} (${shortcut})">#</button>`
    : '#'
  const role = selectable ? ' role="grid" aria-label="Query results" aria-multiselectable="true"' : ''
  return `<table${role}><thead><tr><th>${corner}</th>${headers}</tr></thead><tbody>${rows}</tbody></table>`
}

interface Shown {
  result: engine.Result
  /** The query, if the run had only this result. */
  query: string
  engine: Engine
}

const grid = $('grid')
const bodyRows = () => grid.querySelector('tbody')?.rows
const cellAt = (e: Event) => (e.target as Element).closest<HTMLTableCellElement>('td')

function focusCell(cell: HTMLElement) {
  cell.tabIndex = -1
  cell.focus()
  if (grid.scrollLeft) cell.scrollIntoView({ block: 'nearest', inline: 'nearest' })
}

async function view(cell: HTMLTableCellElement, result: engine.Result) {
  const column = cell.cellIndex - 1
  const value = result.Rows![(cell.parentElement as HTMLTableRowElement).rowIndex - 1]![column]
  if (value === null) return
  const text = await api.Indent(value)
  show(
    result.Columns![column].Name,
    `<pre class="value">${h(text)}</pre><button id="copy" class="primary push">Copy</button>`,
  )
  $('copy').onclick = () => copyWithRetry(() => api.Copy(value), 'value', btn('copy'))
}

/** Lets the user select rows by their number, copy them, and open the value of a cell. */
export function browse(shown: () => Shown) {
  // A new run or page produces a new result. Keep only positions, never detached tables.
  const initial = () => ({ top: 0, left: 0, selected: new Set<number>(), anchor: 0, row: 0, column: 1 })
  const views = new WeakMap<engine.Result, ReturnType<typeof initial>>()
  let position = initial()
  const copy = btn('copySelection')
  function selectionCount() {
    const n = position.selected.size
    copy.hidden = !n
    copy.dataset.count = n ? String(n) : ''
    $('selection').textContent = n ? 'Copy ' + countLabel(shown().result, n) : ''
    $('exportData').querySelector('span')!.textContent = n ? 'Export displayed' : 'Export'
    const all = grid.querySelector('th button')
    if (all) all.ariaPressed = String(n === bodyRows()!.length)
  }
  function clearSelection() {
    const rows = bodyRows()
    if (rows) for (const i of position.selected) rows[i].ariaSelected = null
    position.selected.clear()
    selectionCount()
  }
  grid.addEventListener('focusin', (e) => {
    if (e.target !== grid) grid.tabIndex = -1
    const cell = cellAt(e)
    if (cell) {
      position.row = (cell.parentElement as HTMLTableRowElement).sectionRowIndex
      position.column = cell.cellIndex
    }
  })
  grid.addEventListener('focusout', () => (grid.tabIndex = 0))
  grid.onfocus = () => {
    if (!grid.matches(':focus-visible')) return
    const rows = bodyRows()
    if (!rows?.length) return
    const bounds = grid.getBoundingClientRect()
    const top = bounds.top + grid.querySelector('thead')!.offsetHeight
    const visible = (row: HTMLTableRowElement) => {
      const rect = row.getBoundingClientRect()
      return rect.bottom > top && rect.top < bounds.bottom
    }
    const focus = (row: HTMLTableRowElement) => {
      if (!position.selected.size) position.anchor = row.sectionRowIndex
      focusCell(row.cells[position.column])
    }
    if (visible(rows[position.row])) return focus(rows[position.row])
    for (const row of rows) if (visible(row)) return focus(row)
  }
  function rememberScroll() {
    position.top = grid.scrollTop
    position.left = grid.scrollLeft
  }
  btn('toggleResults').onclick = () => {
    if (!grid.hidden) rememberScroll()
    showResults(!!grid.hidden)
    if (!grid.hidden) grid.scrollTo(position.left, position.top)
  }
  function selectRows(at: number, range: boolean, toggle: boolean) {
    const rows = bodyRows()!
    const count = rows.length
    const { anchor: from, selected } = position
    const select = (i: number) => {
      if (at < 0) return selected.size < count
      if (range) return i >= Math.min(from, at) && i <= Math.max(from, at)
      if (toggle) return selected.has(i) !== (i === at)
      return i === at && !(selected.size === 1 && selected.has(i))
    }
    // Copy uses the set's iteration order, even when rows were picked out of order.
    position.selected = new Set()
    for (let i = 0; i < count; i++) {
      const on = select(i)
      if (on) position.selected.add(i)
      if (on !== selected.has(i)) rows[i].ariaSelected = on ? 'true' : null
    }
    if (!range) position.anchor = at < 0 ? position.row : at
    selectionCount()
  }
  // Selecting several rows must not select their text.
  grid.onmousedown = (e) => {
    if (e.shiftKey && cellAt(e)?.cellIndex === 0) e.preventDefault()
  }
  grid.onclick = (e) => {
    const cell = (e.target as Element).closest<HTMLTableCellElement>('td, th')
    if (!cell) return
    const at = (cell.parentElement as HTMLTableRowElement).rowIndex - 1
    if (cell.cellIndex > 0) {
      // A click also ends the selection of text with the mouse.
      if (at < 0 || !getSelection()!.isCollapsed) return
      clearSelection()
      position.anchor = at
      focusCell(cell)
      return
    }
    selectRows(at, e.shiftKey, e.ctrlKey || e.metaKey)
    if (at >= 0) {
      const cells = (cell.parentElement as HTMLTableRowElement).cells
      const edge = cell.getBoundingClientRect().right
      focusCell(Array.from(cells).find((c) => c.getBoundingClientRect().left >= edge) ?? cells[1])
    }
  }
  grid.ondblclick = (e) => {
    const cell = cellAt(e)
    // Documents are already shown whole.
    const { result } = shown()
    if (cell?.cellIndex && !result.Documents) void view(cell, result)
  }
  const steps: Record<string, [row: number, column: number]> = {
    ArrowUp: [-1, 0],
    ArrowDown: [1, 0],
    ArrowLeft: [0, -1],
    ArrowRight: [0, 1],
  }
  grid.onkeydown = (e) => {
    if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'a') {
      const all = grid.querySelector('th button')
      if (!all) return
      e.preventDefault()
      if (all.ariaPressed !== 'true') selectRows(-1, false, false)
      return
    }
    if (e.ctrlKey || e.metaKey || e.altKey) return
    const cell = cellAt(e)
    if (e.key === 'Tab') {
      // Focusing a sticky header can scroll the current row out of view.
      if (cell && e.shiftKey) {
        e.preventDefault()
        grid.querySelector('button')!.focus({ preventScroll: true })
      } else if (e.target instanceof HTMLButtonElement && !e.shiftKey) {
        e.preventDefault()
        focusCell(grid.querySelector('tbody')!.rows[position.row].cells[position.column])
      }
      return
    }
    const row = cell?.parentElement as HTMLTableRowElement | undefined
    const step = steps[e.key]
    if (e.key === 'Escape' && position.selected.size) {
      e.preventDefault()
      clearSelection()
      position.anchor = position.row
      return
    }
    if (e.shiftKey && row && e.key === ' ') {
      e.preventDefault()
      if (!e.repeat) selectRows(row.sectionRowIndex, false, true)
      return
    }
    if (e.shiftKey && !step?.[0]) return
    if (e.key === 'Enter' && cell) void view(cell, shown().result)
    else if (step) {
      const next = cell && row
        ? grid.querySelector('table')!.rows[row.rowIndex + step[0]]?.cells[
            cell.cellIndex + step[1]
          ]
        : bodyRows()?.[0]?.cells[1]
      if (next?.tagName === 'TD' && next.cellIndex) {
        const at = (next.parentElement as HTMLTableRowElement).sectionRowIndex
        if (e.shiftKey) selectRows(at, true, false)
        else position.anchor = at
        focusCell(next)
      }
    } else return
    e.preventDefault()
  }
  function copyMenu(e: Event, cell?: HTMLTableCellElement) {
    const { result, query, engine } = shown()
    const at = cell ? (cell.parentElement as HTMLTableRowElement).sectionRowIndex : -1
    const rows = !cell || position.selected.has(at)
      ? Array.from(position.selected, (i) => result.Rows![i])
      : [result.Rows![at]]
    const count = countLabel(result, rows.length)
    const what = 'Copy ' + (rows.length === 1 ? nounOf(result) : count) + ' as '
    const menu = $('cellMenu')
    menu.querySelector<HTMLElement>('.note')!.hidden = !cell
    $('cellName').hidden = $('viewValue').hidden = $('copyValue').hidden = !cell
    if (cell) {
      const column = cell.cellIndex - 1
      const value = result.Rows![at]![column] ?? null
      $('cellName').textContent = result.Columns![column]?.Name ?? 'Row ' + cell.textContent
      btn('viewValue').disabled = btn('copyValue').disabled = value === null
      $('viewValue').onclick = () => view(cell, result)
      $('copyValue').onclick = () => copyWithRetry(() => api.Copy(value!), 'value')
    }
    $('copyCSV').hidden = !!result.Documents
    $('copyInsert').hidden = !engine.insert
    $('copyCSV').textContent = what + 'CSV'
    $('copyJSON').textContent = what + 'JSON Lines'
    $('copyInsert').textContent = what + 'INSERT'
    $('copyCSV').onclick = () => copyWithRetry(() => api.CopyRows({ ...result, Rows: rows }, 'csv'), count + ' as CSV')
    $('copyJSON').onclick = () => copyWithRetry(() => api.CopyRows({ ...result, Rows: rows }, 'jsonl'), count + ' as JSON Lines')
    $('copyInsert').onclick = () =>
      copyWithRetry(() => api.Copy(engine.insert!(result.Columns!, rows, query)), count + ' as INSERT')
    if (cell) return openMenu(menu, e)
    const rect = copy.getBoundingClientRect()
    copy.ariaExpanded = 'true'
    openMenu(menu, e, { clientX: rect.left, clientY: rect.bottom })
  }
  copy.onclick = copyMenu
  grid.oncontextmenu = (e) => {
    const cell = cellAt(e)
    if (cell) copyMenu(e, cell)
  }
  return (result: engine.Result | undefined, html: string) => {
    if (!grid.hidden) rememberScroll()
    grid.innerHTML = html
    grid.tabIndex = 0
    position = (result && views.get(result)) ?? initial()
    if (result) views.set(result, position)
    selectionCount()
    const rows = bodyRows()
    if (rows) for (const i of position.selected) rows[i].ariaSelected = 'true'
    if (!grid.hidden) grid.scrollTo(position.left, position.top)
  }
}
