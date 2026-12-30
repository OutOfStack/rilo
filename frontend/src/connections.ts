import * as api from './api'
import { Events } from '@wailsio/runtime'
import type { profiles, app } from './api'
import { $, btn, input, icon, escape as h, modal, openMenu, reason, show } from './ui'
import { engineOf, engines } from './engines'

// The name of a file is the last part of its path.
export const databaseOf = (p: profiles.Profile) =>
  engineOf(p).file ? p.Database.split(/[\\/]/).pop()! : p.Database
export const shortName = (p: profiles.Profile) =>
  p.Alias || databaseOf(p) + (engineOf(p).file ? '' : ' @ ' + p.Host)
const nameOf = (p: profiles.Profile) =>
  p.Alias || (p.Environment ? p.Environment + ' · ' : '') + (p.Guard ? 'R/O · ' : '') + shortName(p)
export const targetOf = (p: profiles.Profile) =>
  engineOf(p).file
    ? p.Database
    : `${p.Username && p.Username + ' @ '}${p.Host}:${p.Port} / ${p.Database}`

export const environmentTag = ({ Environment: name }: profiles.Profile) =>
  name && `<span class="tag ${h(name.toLowerCase())}">${h(name.toUpperCase())}</span>`

const passwordField = (p: profiles.Profile) =>
  `<label>Password<input type="password" id="password" autocomplete="off" placeholder="${p.Remember ? 'Saved in OS vault' : ''}"></label>`

export function connections(
  focus: (id: string) => void,
  changed: (id: string, retargeted?: boolean) => void,
) {
  let selected = ''
  let dragged = ''
  const live = new Map<string, app.Connection>()
  const databases = $('databases')
  let list: profiles.Profile[] = []
  async function refresh() {
    list = (await api.Profiles()) ?? []
    draw()
  }
  function badge(p: profiles.Profile) {
    const connected = live.has(p.ID)
    const engine = engineOf(p)
    const label = engine.name + (connected ? ', connected' : ', disconnected')
    return `<span class="badge${connected ? ' live' : ''}" role="img" aria-label="${label}" title="${label}">${engine.badge}</span>`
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
    for (const [i, p] of list.entries()) {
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
        (p.Guard
          ? `<span class="lock" role="img" aria-label="Read-only" title="Read-only">${icon('lock')}</span>`
          : '') +
        environmentTag(p)
      row.onclick = () => {
        if (live.has(p.ID) && p.ID !== selected) focus(p.ID)
        else openProfile(p)
      }
      row.oncontextmenu = (e) => {
        $('dbName').textContent = nameOf(p)
        $('dbHint').hidden = !live.has(p.ID)
        btn('dbEdit').disabled = btn('dbDelete').disabled = live.has(p.ID)
        $('dbEdit').onclick = () => edit(p, true)
        $('dbCopy').onclick = () => duplicate(p)
        $('dbDelete').onclick = () => remove(p, () => modal.close())
        openMenu($('dbMenu'), e)
      }
      row.draggable = true
      row.ondragstart = () => (dragged = p.ID)
      row.ondragend = () => (dragged = '')
      row.ondragleave = () => delete row.dataset.drop
      row.ondragover = (e) => {
        if (!dragged) return
        e.preventDefault()
        const { top, height } = row.getBoundingClientRect()
        row.dataset.drop = e.clientY < top + height / 2 ? 'before' : 'after'
      }
      row.ondrop = (e) => {
        if (!dragged) return
        e.preventDefault()
        const to = row.dataset.drop === 'after' ? i + 1 : i
        const from = list.findIndex((p) => p.ID === dragged)
        delete row.dataset.drop
        // Taking the row out moves everything below it up.
        void move(dragged, from < to ? to - 1 : to)
      }
      row.setAttribute('aria-keyshortcuts', 'Alt+ArrowUp Alt+ArrowDown')
      row.onkeydown = (e) => {
        if (!e.altKey || (e.key !== 'ArrowUp' && e.key !== 'ArrowDown')) return
        e.preventDefault()
        void move(p.ID, e.key === 'ArrowUp' ? i - 1 : i + 1)
      }
      databases.append(row)
    }
    databases.querySelector('[aria-current=true]')?.scrollIntoView({ block: 'nearest' })
  }
  async function move(id: string, to: number) {
    if (to < 0 || to >= list.length || list[to].ID === id) return
    await api.MoveProfile(id, to)
    await refresh()
    databases.querySelectorAll('button')[to]?.focus()
  }
  async function duplicate(p: profiles.Profile) {
    const { ID } = await api.NewProfile()
    // A saved alias would keep the read-only mark after the mode is turned off.
    const Alias = nameOf({ ...p, Guard: false }) + ' copy'
    edit({ ...p, ID, Alias, Remember: false }, false)
  }
  function remove(p: profiles.Profile, done: () => unknown) {
    show(
      'Delete ' + nameOf(p) + '?',
      '<p>The profile and saved password will be deleted. SQL drafts and advanced settings will remain on disk.</p><button class="outline danger push" id="delete">Delete connection</button>',
    )
    $('delete').onclick = async () => {
      await api.DeleteProfile(p.ID)
      await refresh()
      changed(p.ID)
      await done()
    }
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
    const { file } = engineOf(p)
    show(
      'Connect to ' + nameOf(p),
      `<form autocomplete="off">
 <p class="target">${h(targetOf(p))}</p>
 <p>${p.Guard ? 'Read-only' : 'Writes enabled'}${file ? '' : p.TLS ? ' · TLS' : ' · Unencrypted'}</p>
 ${file ? '' : passwordField(p)}
 <p id="feedback" aria-live="polite"></p>
 <div class="row"><button id="edit" type="button" class="outline">Edit connection</button>
 <button type="submit" id="connect" class="primary push">Connect</button></div></form>`,
    )
    $('edit').onclick = () => edit(p, true)
    onSubmit((_, pass) => connect(p, pass))
    $(p.Remember || file ? 'connect' : 'password').focus()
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
      `<div class="list">${list.map((p) => `<div class="row"><button>${badge(p)}<b>${h(nameOf(p))}</b><small>${h(p.Alias ? [databaseOf(p), p.Environment, p.Guard && 'R/O'].filter(Boolean).join(' · ') : engineOf(p).file ? p.Database : p.Username)}</small></button><button>Duplicate</button></div>`).join('')}</div>
 <button id="new" class="primary push">${icon('plus')}New connection</button>`,
    )
    document.querySelectorAll<HTMLElement>('.list .row').forEach((row, i) => {
      const [open, copy] = row.querySelectorAll('button')
      open.onclick = () => (live.has(list[i].ID) ? openProfile(list[i]) : edit(list[i], true))
      copy.onclick = () => duplicate(list[i])
    })
    $('new').onclick = addProfile
  }
  function edit(p: profiles.Profile, saved: boolean) {
    const checked = (b: boolean) => (b ? 'checked' : '')
    const engine = engineOf(p)
    const { file, ports } = engine
    show(
      saved ? 'Edit connection' : 'New connection',
      `<form autocomplete="off">
 <div class="row muted">${icon('db')}${
   saved
     ? engine.name
     : `<select id="kind" aria-label="Engine">${Object.entries(engines)
         .map(([kind, { name }]) => `<option value="${kind}">${name}</option>`)
         .join('')}</select>`
 }<button type="button" class="push" id="advanced">Edit advanced file ↗</button></div>
 ${
   file
     ? `<div class="formFile"><label>Database file<input id="db" required value="${h(p.Database)}"></label>
 <button type="button" id="choose" class="outline">Choose file…</button></div>`
     : `<div class="formHost"><label>Host<input id="host" required value="${h(p.Host)}" placeholder="127.0.0.1"></label>
 <label>${engine.portLabel}<input type="number" id="port" min="1" max="65535" required value="${p.Port}"></label></div>
 <label>${engine.databaseLabel ?? 'Database'}<input id="db" required value="${h(p.Database)}"></label>
 <label>Username${engine.anonymous ? ' (if required)' : ''}<input id="user" ${engine.anonymous ? '' : 'required'} value="${h(p.Username)}"></label>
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
        (safe.checked ? 'Writes and imports are blocked.' : engine.writes)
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
        const fresh = { ...(await api.NewProfile()), ...engines[kind.value].defaults }
        edit({ ...fresh, ID: p.ID, Engine: kind.value, Alias, Environment, Guard }, false)
        $('kind').focus()
      }
    }
    if (ports)
      input('tls').onchange = () => {
        // Follow the usual ports. Keep any other one.
        const [to, from] = input('tls').checked ? ports : [...ports].reverse()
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
    if (saved) $('remove').onclick = () => remove(p, picker)
    onSubmit(async (action, pass) => {
      const profile = values()
      if (action === 'test') {
        const i = await api.Test(profile, pass)
        feedback.textContent =
          `Connected · ${engine.name} ` +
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
    badge,
    select(id: string) {
      selected = id
      draw()
    },
  }
}
