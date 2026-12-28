import type { engine } from './api'
import { escape as h } from './ui'

export function table(r: engine.Result) {
  const numeric = r.Columns!.map((c) =>
    /^((nullable|lowcardinality)\()*((big|small|tiny|u)?int(eger|\d+)?|numeric|decimal\d*|real|double|b?float\d*|oid)\b/i.test(
      c.Type,
    ),
  )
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
