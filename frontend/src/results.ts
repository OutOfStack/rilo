import type { postgres } from './api'
import { escape as h } from './ui'

export function table(r: postgres.Result) {
  const numeric = r.Columns!.map((c) => /^(int[248]|numeric|float[48]|oid)$/.test(c.Type))
  const headers = r
    .Columns!.map(
      (c, i) =>
        '<th class="' +
        (numeric[i] ? 'numeric' : '') +
        '">' +
        h(c.Name) +
        '<span>' +
        h(c.Type) +
        '</span></th>',
    )
    .join('')
  const rows = r
    .Rows!.map(
      (row, n) =>
        '<tr><td>' +
        (n + 1) +
        '</td>' +
        row!
          .map((v, i) =>
            v === null
              ? '<td class="null">NULL</td>'
              : '<td class="' + (numeric[i] ? 'numeric' : '') + '">' + h(v) + '</td>',
          )
          .join('') +
        '</tr>',
    )
    .join('')
  return (
    '<table><thead><tr><th>#</th>' + headers + '</tr></thead><tbody>' + rows + '</tbody></table>'
  )
}
