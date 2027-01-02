import type { engine } from './api'
import * as api from './api'
import { isNumeric } from './engines'
import type { Engine } from './engines'
import { $, escape as h, btn, modal, openMenu, show } from './ui'

/** What one line of a result is called. */
export const nounOf = (r: engine.Result) => (r.Documents ? 'document' : 'row')

/** Builds the grid. Its first row has the number after start. */
export function table(r: engine.Result, start = 0) {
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
  return (
    '<table><thead><tr><th>#</th>' + headers + '</tr></thead><tbody>' + rows + '</tbody></table>'
  )
}

interface Shown {
  result: engine.Result
  /** The query, if the run had only this result. */
  query: string
  engine: Engine
}

const grid = $('grid')
const isSelected = (row: Element) => row.ariaSelected === 'true'
const bodyRows = () => [...grid.querySelectorAll<HTMLTableRowElement>('tbody tr')]
const cellAt = (e: Event) => (e.target as Element).closest<HTMLTableCellElement>('td')

function focusCell(cell: HTMLElement) {
  cell.tabIndex = -1
  cell.focus()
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
  $('copy').onclick = async () => {
    await api.Copy(value)
    modal.close()
  }
}

/** Lets the user select rows by their number, copy them, and open the value of a cell. */
export function browse(shown: () => Shown) {
  // Another result has other rows, so Shift then selects from its first one.
  let anchor: HTMLElement | undefined
  // Selecting several rows must not select their text.
  grid.onmousedown = (e) => {
    if (e.shiftKey && cellAt(e)?.cellIndex === 0) e.preventDefault()
  }
  grid.onclick = (e) => {
    const cell = (e.target as Element).closest<HTMLTableCellElement>('td, th')
    if (!cell) return
    const rows = bodyRows()
    const at = (cell.parentElement as HTMLTableRowElement).rowIndex - 1
    if (cell.cellIndex > 0) {
      // A click also ends the selection of text with the mouse.
      if (at < 0 || !getSelection()!.isCollapsed) return
      rows.forEach((row) => (row.ariaSelected = null))
      focusCell(cell)
      return
    }
    const chosen = rows.filter(isSelected)
    const from = Math.max(0, rows.indexOf(anchor as HTMLTableRowElement))
    const select = (row: HTMLElement, i: number) => {
      if (at < 0) return chosen.length < rows.length
      if (e.shiftKey) return i >= Math.min(from, at) && i <= Math.max(from, at)
      if (e.ctrlKey || e.metaKey) return isSelected(row) !== (i === at)
      return i === at && !(chosen.length === 1 && isSelected(row))
    }
    rows.forEach((row, i) => (row.ariaSelected = select(row, i) ? 'true' : null))
    if (!e.shiftKey) anchor = rows[Math.max(0, at)]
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
    if (e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return
    const cell = cellAt(e)
    const step = steps[e.key]
    if (e.key === 'Enter' && cell) void view(cell, shown().result)
    else if (step) {
      const row = cell?.parentElement as HTMLTableRowElement | undefined
      const next = cell
        ? grid.querySelector('table')!.rows[row!.rowIndex + step[0]]?.cells[
            cell.cellIndex + step[1]
          ]
        : bodyRows()[0]?.cells[1]
      if (next?.tagName === 'TD' && next.cellIndex) focusCell(next)
    } else return
    e.preventDefault()
  }
  grid.oncontextmenu = (e) => {
    const cell = cellAt(e)
    if (!cell) return
    const { result, query, engine } = shown()
    const row = cell.parentElement as HTMLTableRowElement
    // The index of a row is slow to read in a long table.
    const all = bodyRows()
    const rows = isSelected(row)
      ? result.Rows!.filter((_, i) => isSelected(all[i]))
      : [result.Rows![row.rowIndex - 1]]
    const column = cell.cellIndex - 1
    const value = result.Rows![row.rowIndex - 1]![column] ?? null
    const noun = nounOf(result)
    const what = 'Copy ' + (rows.length === 1 ? noun : `${rows.length} ${noun}s`) + ' as '
    $('cellName').textContent = result.Columns![column]?.Name ?? 'Row ' + row.cells[0].textContent
    btn('viewValue').disabled = btn('copyValue').disabled = value === null
    $('viewValue').onclick = () => view(cell, result)
    $('copyValue').onclick = () => api.Copy(value!)
    $('copyCSV').hidden = !!result.Documents
    $('copyInsert').hidden = !engine.insert
    $('copyCSV').textContent = what + 'CSV'
    $('copyJSON').textContent = what + 'JSON Lines'
    $('copyInsert').textContent = what + 'INSERT'
    $('copyCSV').onclick = () => api.CopyRows({ ...result, Rows: rows }, 'csv')
    $('copyJSON').onclick = () => api.CopyRows({ ...result, Rows: rows }, 'jsonl')
    $('copyInsert').onclick = () => api.Copy(engine.insert!(result.Columns!, rows, query))
    openMenu($('cellMenu'), e)
  }
}
