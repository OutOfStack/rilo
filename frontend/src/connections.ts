import * as api from './api'
import { Events } from '@wailsio/runtime'
import type { profiles, app } from './api'
import { $, btn, input, icon, escape as h, modal, reason, show } from './ui'

// ponytail: engine checks are fine for three engines. Before adding a fourth, replace them with one description per engine.
export const isSQLite = (p?: profiles.Profile) => p?.Engine === 'sqlite'
export const isClickHouse = (p?: profiles.Profile) => p?.Engine === 'clickhouse'
export const engineOf = (p: profiles.Profile) =>
  isSQLite(p) ? 'SQLite' : isClickHouse(p) ? 'ClickHouse' : 'PostgreSQL'
// A SQLite database is a file path. Its name is the last part.
export const databaseOf = (p: profiles.Profile) =>
  isSQLite(p) ? p.Database.split(/[\\/]/).pop()! : p.Database
export const shortName = (p: profiles.Profile) =>
  p.Alias || databaseOf(p) + (isSQLite(p) ? '' : ' @ ' + p.Host)
const nameOf = (p: profiles.Profile) =>
  p.Alias || (p.Environment ? p.Environment + ' · ' : '') + shortName(p)
export const targetOf = (p: profiles.Profile) =>
  isSQLite(p) ? p.Database : `${p.Username} @ ${p.Host}:${p.Port} / ${p.Database}`

const passwordField = (p: profiles.Profile) =>
  `<label>Password<input type="password" id="password" autocomplete="off" placeholder="${p.Remember ? 'Saved in OS vault' : ''}"></label>`

export function connections(
  focus: (id: string) => void,
  changed: (id: string, retargeted?: boolean) => void,
) {
  let selected = ''
  const live = new Map<string, app.Connection>()
  const databases = $('databases')
  let list: profiles.Profile[] = []
  async function refresh() {
    list = (await api.Profiles()) ?? []
    draw()
  }
  function badge(p: profiles.Profile) {
    const connected = live.has(p.ID)
    const label = engineOf(p) + (connected ? ', connected' : ', disconnected')
    return `<span class="badge${connected ? ' live' : ''}" role="img" aria-label="${label}" title="${label}">${isSQLite(p) ? 'SL' : isClickHouse(p) ? 'CH' : 'PG'}</span>`
  }
  function draw() {
    const current = profile(selected)
    $('engine').innerHTML = current ? badge(current) : icon('db')
    databases.replaceChildren()
    if (!list.length) {
      databases.innerHTML = '<button class="muted">' + icon('db') + 'Add a connection</button>'
      databases.querySelector('button')!.onclick = addProfile
      return
    }
    for (const p of list) {
      const row = document.createElement('button')
      row.title = nameOf(p) + ' · ' + targetOf(p)
      row.setAttribute('aria-current', String(p.ID === selected))
      row.classList.toggle('connected', live.has(p.ID))
      if (live.has(p.ID)) row.title += ' · Connected'
      row.innerHTML =
        badge(p) +
        '<span class="name">' +
        h(shortName(p)) +
        '</span>' +
        (p.Environment
          ? '<span class="tag ' +
            h(p.Environment.toLowerCase()) +
            '">' +
            h(p.Environment.toUpperCase()) +
            '</span>'
          : '')
      row.onclick = () => {
        if (live.has(p.ID) && p.ID !== selected) focus(p.ID)
        else openProfile(p)
      }
      databases.append(row)
    }
    databases.querySelector('[aria-current=true]')?.scrollIntoView({ block: 'nearest' })
  }
  async function addProfile() {
    edit(await api.NewProfile(), false)
  }
  function offline(id: string) {
    live.delete(id)
    changed(id)
    draw()
  }
  Events.On('idle-disconnect', ({ data: token }) => {
    for (const [id, c] of live) if (c.Token === token) offline(id)
  })
  function openProfile(p: profiles.Profile) {
    const c = live.get(p.ID)
    if (c) {
      show(
        'Connected to ' + nameOf(p),
        `<p class="target">${h(targetOf(p))}</p>
 <p>Disconnect ends this database’s sessions. Your SQL tabs stay open. Finish running queries and transactions first.</p>
 <div class="row"><button id="leave" class="outline danger push">Disconnect</button></div>`,
      )
      $('leave').onclick = async () => {
        await api.Disconnect(c.Token)
        modal.close()
        offline(p.ID)
      }
      return
    }
    show(
      'Connect to ' + nameOf(p),
      `<form autocomplete="off">
 <p class="target">${h(targetOf(p))}</p>
 <p>${p.Guard ? 'Read-only' : 'Writes enabled'}${isSQLite(p) ? '' : p.TLS ? ' · TLS' : ' · Unencrypted'}</p>
 ${isSQLite(p) ? '' : passwordField(p)}
 <p id="feedback" aria-live="polite"></p>
 <div class="row"><button id="edit" type="button" class="outline">Edit connection</button>
 <button type="submit" id="connect" class="primary push">Connect</button></div></form>`,
    )
    $('edit').onclick = () => edit(p, true)
    onSubmit((_, pass) => connect(p, pass))
    $(p.Remember || isSQLite(p) ? 'connect' : 'password').focus()
  }
  async function connect(profile: profiles.Profile, pass: string) {
    // The selected tab can be blank or offline. Fall back to the latest connection.
    const previous = live.has(selected) ? selected : ([...live.keys()].at(-1) ?? '')
    const disconnect = (await api.Settings()).DisconnectPrevious
      ? live.get(previous)?.Token
      : undefined
    const c = await api.Connect(profile, pass, disconnect || '')
    if (disconnect) offline(previous)
    live.set(profile.ID, c)
    modal.close()
    focus(profile.ID)
  }
  async function picker() {
    if (!list.length) return addProfile()
    show(
      'Connections',
      `<div class="list">${list.map((p) => `<div class="row"><button>${badge(p)}<b>${h(nameOf(p))}</b><small>${h(p.Alias ? [databaseOf(p), p.Environment].filter(Boolean).join(' · ') : isSQLite(p) ? p.Database : p.Username)}</small></button><button>Duplicate</button></div>`).join('')}</div>
 <button id="new" class="primary push">${icon('plus')}New connection</button>`,
    )
    document.querySelectorAll<HTMLElement>('.list .row').forEach((row, i) => {
      const [open, copy] = row.querySelectorAll('button')
      open.onclick = () => (live.has(list[i].ID) ? openProfile(list[i]) : edit(list[i], true))
      copy.onclick = async () =>
        edit(
          {
            ...list[i],
            ID: (await api.NewProfile()).ID,
            Remember: false,
            Alias: nameOf(list[i]) + ' copy',
          },
          false,
        )
    })
    $('new').onclick = addProfile
  }
  function edit(p: profiles.Profile, saved: boolean) {
    const checked = (b: boolean) => (b ? 'checked' : '')
    const file = isSQLite(p)
    show(
      saved ? 'Edit connection' : 'New connection',
      `<form autocomplete="off">
 <div class="row muted">${icon('db')}${
   saved
     ? engineOf(p)
     : '<select id="kind" aria-label="Engine"><option value="">PostgreSQL</option><option value="sqlite">SQLite</option><option value="clickhouse">ClickHouse</option></select>'
 }<button type="button" class="push" id="advanced">Edit advanced file ↗</button></div>
 ${
   file
     ? `<div class="formFile"><label>Database file<input id="db" required value="${h(p.Database)}"></label>
 <button type="button" id="choose" class="outline">Choose file…</button></div>`
     : `<div class="formHost"><label>Host<input id="host" required value="${h(p.Host)}" placeholder="127.0.0.1"></label>
 <label>${isClickHouse(p) ? 'HTTP port' : 'Port'}<input type="number" id="port" min="1" max="65535" required value="${p.Port}"></label></div>
 <label>Database<input id="db" required value="${h(p.Database)}"></label>
 <label>Username<input id="user" required value="${h(p.Username)}"></label>
 ${passwordField(p)}
 <label class="row"><input type="checkbox" id="remember" ${checked(p.Remember)}>Remember password in OS vault</label>`
 }
 <div class="pair"><label>Alias (optional)<input id="name" value="${h(p.Alias)}"></label>
 <label>Environment (optional)<select id="env"><option value="">None</option><option>Local</option><option>Test</option><option>Prod</option></select></label></div>
 <div class="row">${file ? '' : `<label class="row"><input id="tls" type="checkbox" ${checked(p.TLS)} aria-describedby="hint">Use TLS</label>`}
 <label class="row"><input id="safe" type="checkbox" ${checked(p.Guard)} aria-describedby="hint">Read-only mode</label></div>
 <p class="note" id="hint"></p>
 <p id="feedback" aria-live="polite"></p>
 <div class="row"><button id="test" type="submit" class="outline">${icon('flask')}Test connection</button>
 ${saved ? '<button class="danger" type="button" id="remove">Delete</button>' : ''}
 <button type="submit" id="save" class="push outline">Save</button>
 <button type="submit" id="connect" class="primary">Save &amp; connect</button></div></form>`,
    )
    const env = $('env') as HTMLSelectElement,
      safe = input('safe'),
      feedback = $('feedback')
    env.value = p.Environment
    const values = (): profiles.Profile => ({
      ID: p.ID,
      Engine: p.Engine,
      Alias: input('name').value.trim(),
      Environment: env.value,
      Host: file ? '' : input('host').value.trim(),
      Port: file ? 0 : input('port').valueAsNumber,
      Database: file ? input('db').value.trim() : input('db').value,
      Username: file ? '' : input('user').value,
      Remember: !file && input('remember').checked,
      Guard: safe.checked,
      TLS: !file && input('tls').checked,
    })
    function rules() {
      const now = values()
      input('name').placeholder = nameOf({
        ...now,
        Alias: '',
        Database: now.Database || (file ? 'file' : 'database'),
        Host: now.Host || 'host',
      })
      $('hint').textContent =
        (file || now.TLS ? '' : 'TLS is off. Traffic is unencrypted. ') +
        (safe.checked
          ? 'Writes and imports are blocked.'
          : isClickHouse(p)
            ? 'Writes enabled. ClickHouse cannot roll them back.'
            : 'Writes enabled. Statements outside a transaction commit automatically.')
      feedback.textContent = ''
    }
    const form = document.querySelector('form')!
    form.oninput = rules
    env.onchange = () => {
      // A safe default for Prod that can still be turned off.
      if (env.value === 'Prod') safe.checked = true
      rules()
    }
    rules()
    if (!saved) {
      const kind = $('kind') as HTMLSelectElement
      kind.value = p.Engine
      kind.onchange = async () => {
        const { Alias, Environment, Guard } = values()
        const fresh = await api.NewProfile()
        if (kind.value) fresh.Database = ''
        if (kind.value === 'clickhouse')
          Object.assign(fresh, { Port: 8443, Database: 'default', Username: 'default' })
        edit({ ...fresh, ID: p.ID, Engine: kind.value, Alias, Environment, Guard }, false)
        $('kind').focus()
      }
    }
    if (isClickHouse(p))
      input('tls').onchange = () => {
        // Follow the usual ports. Keep any other one.
        const [from, to] = input('tls').checked ? ['8123', '8443'] : ['8443', '8123']
        if (input('port').value === from) input('port').value = to
      }
    if (file)
      $('choose').onclick = async () => {
        const path = await api.ChooseDatabaseFile()
        if (!path) return
        input('db').value = path
        rules()
      }
    $('advanced').onclick = () => api.EditAdvanced(p.ID, p.Engine)
    if (saved)
      $('remove').onclick = () => {
        show(
          'Delete ' + nameOf(p) + '?',
          '<p>The profile and saved password will be deleted. SQL drafts and advanced settings will remain on disk.</p><button class="outline danger push" id="delete">Delete connection</button>',
        )
        $('delete').onclick = async () => {
          await api.DeleteProfile(p.ID)
          await refresh()
          changed(p.ID)
          await picker()
        }
      }
    onSubmit(async (action, pass) => {
      const profile = values()
      if (action === 'test') {
        const i = await api.Test(profile, pass)
        feedback.textContent =
          `Connected · ${engineOf(p)} ` +
          i.Version +
          ' · ' +
          i.Database +
          (i.User && ' as ' + i.User) +
          ' · ' +
          i.Latency +
          ' ms'
        return
      }
      // Saving replaces the remembered password, so check the new one first.
      if (action === 'connect' && profile.Remember && pass) await api.Test(profile, pass)
      await api.SaveProfile(profile, pass)
      await refresh()
      const retargeted =
        p.Host !== profile.Host || p.Port !== profile.Port || p.Database !== profile.Database
      changed(profile.ID, retargeted)
      if (action === 'save') {
        await picker()
        return
      }
      await connect(profile, pass)
    })
    $(file ? 'db' : saved ? 'password' : 'host').focus()
  }
  function onSubmit(submit: (action: string, pass: string) => Promise<void>) {
    const feedback = $('feedback')
    document.querySelector('form')!.onsubmit = async (e) => {
      e.preventDefault()
      const action = e.submitter?.id || 'connect'
      const pass = document.querySelector<HTMLInputElement>('#password')?.value ?? ''
      const controls = document.querySelectorAll<
        HTMLInputElement | HTMLButtonElement | HTMLSelectElement
      >('dialog :is(input, select, button):enabled:not(#windowButtons *)')
      controls.forEach((c) => (c.disabled = true))
      modal.oncancel = (e) => e.preventDefault()
      feedback.className = 'notice'
      feedback.textContent =
        action === 'connect' ? 'Connecting…' : action === 'save' ? 'Saving…' : 'Testing…'
      try {
        await submit(action, pass)
      } catch (err) {
        feedback.className = 'error'
        feedback.textContent = reason(err)
      } finally {
        modal.oncancel = null
        controls.forEach((c) => (c.disabled = false))
      }
    }
  }
  const profile = (id: string) => list.find((p) => p.ID === id)
  btn('profile').onclick = () => {
    const p = profile(selected)
    if (p) openProfile(p)
    else void picker()
  }
  btn('addProfile').onclick = addProfile
  return {
    ready: refresh(),
    picker,
    profile,
    live,
    select(id: string) {
      selected = id
      draw()
    },
  }
}
