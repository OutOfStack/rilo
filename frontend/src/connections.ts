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

function sidebarName(p: profiles.Profile) {
  // Keep the region when the final segment repeats the environment badge.
  const parts = p.Alias.split(/\s+[-–—·]\s+/)
  if (p.Environment && parts.length >= 3) {
    const env = parts[parts.length - 1].toLowerCase()
    if (env === p.Environment.toLowerCase() || (p.Environment === 'Prod' && env === 'production')) parts.pop()
    return `<span class="name regional">${parts.map((part) => `<span>${h(part)}</span>`).join('')}</span>`
  }
  const name = Array.from(shortName(p))
  const lastWord = name.length - name.lastIndexOf(' ') - 1
  const tail = lastWord >= 5 && lastWord <= 12 ? lastWord : 9
  return `<span class="name"><span>${h(name.slice(0, -tail).join(''))}</span><span>${h(name.slice(-tail).join(''))}</span></span>`
}

export const endpointOf = (p: profiles.Profile) =>
  engineOf(p).file ? databaseOf(p) : `${p.Host}:${p.Port} / ${p.Database}`

export const targetOf = (p: profiles.Profile) =>
  engineOf(p).file
    ? p.Database
    : `${p.Username && p.Username + ' @ '}${endpointOf(p)}`

export const environmentTag = ({ Environment: name }: profiles.Profile) =>
  name && `<span class="tag ${h(name.toLowerCase())}">${h(name.toUpperCase())}</span>`

export const targetParagraph = (p: profiles.Profile) =>
  `<p class="target">${environmentTag(p)} ${h(targetOf(p))}</p>`

const accessTag = (p: profiles.Profile) => p.Guard ? 'Read-only' : '<span class="danger">Writes enabled</span>'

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
    btn('findProfile').disabled = !list.length
    $('engine').innerHTML = current ? badge(current) : icon('db')
    databases.replaceChildren()
    if (!list.length) {
      databases.innerHTML = '<button class="muted">' + icon('db') + 'Add a connection</button>'
      databases.querySelector('button')!.onclick = addProfile
      return
    }
    for (const [i, p] of list.entries()) {
      const row = document.createElement('button')
      const access = p.Guard ? 'Read-only' : 'Writes enabled'
      row.title = nameOf(p) + ' · ' + targetOf(p)
      row.setAttribute('aria-current', String(p.ID === selected))
      row.classList.toggle('connected', live.has(p.ID))
      if (live.has(p.ID)) row.title += ' · Connected'
      row.innerHTML =
        badge(p) +
        sidebarName(p) +
        `<span class="access" role="img" aria-label="${access}" title="${access}">${icon(p.Guard ? 'lock' : 'write')}</span>` +
        environmentTag(p)
      row.onclick = () => choose(p)
      row.oncontextmenu = (e) => {
        $('dbName').textContent = nameOf(p)
        $('dbHint').hidden = $('dbDisconnect').hidden = !live.has(p.ID)
        $('dbDisconnect').onclick = () => openProfile(p)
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
  async function duplicate(p: profiles.Profile, back?: () => void) {
    const { ID } = await api.NewProfile()
    // A saved alias would keep the read-only mark after the mode is turned off.
    const Alias = nameOf({ ...p, Guard: false }) + ' copy'
    edit({ ...p, ID, Alias, Remember: false }, false, back)
  }
  function remove(p: profiles.Profile, done: () => unknown, cancel?: () => void) {
    show(
      'Delete ' + nameOf(p) + '?',
      '<p>The profile and saved password will be deleted. SQL drafts and advanced settings will remain on disk.</p><button class="outline danger push" id="delete">Delete connection</button>',
      cancel,
    )
    if (cancel) btn('back').ariaLabel = btn('back').title = 'Back to edit connection'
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
  function choose(p: profiles.Profile, back?: () => void) {
    if (live.has(p.ID)) {
      modal.close()
      focus(p.ID)
    } else openProfile(p, back)
  }
  Events.On('idle-disconnect', ({ data: token }) => {
    for (const [id, c] of live) if (c.Token === token) offline(id)
  })
  function openProfile(p: profiles.Profile, back?: () => void) {
    const c = live.get(p.ID)
    const target = targetParagraph(p)
    if (c) {
      show(
        'Connected to ' + nameOf(p),
        `${target}
 <p>Disconnect ends this database’s sessions. Your SQL tabs stay open. Finish running queries and transactions first.</p>
 <div class="row"><button id="leave" class="outline danger push">Disconnect</button></div>`,
        back,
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
 ${target}
 <p>${accessTag(p)}${file ? '' : p.TLS ? ' · TLS' : ' · Unencrypted'}</p>
 ${file ? '' : passwordField(p)}
 <p id="feedback" aria-live="polite"></p>
 <div class="row"><button id="edit" type="button" class="outline">Edit connection</button>
 <button type="submit" id="connect" class="primary push">Connect</button></div></form>`,
      back,
    )
    $('edit').onclick = () => edit(p, true, back)
    onSubmit((_, pass) => connect(p, pass))
    $(p.Remember || file ? 'connect' : 'password').focus()
  }
  async function pending<T>(id: string, request: Promise<T>) {
    const feedback = $('feedback')
    const stop = document.createElement('button')
    stop.type = 'button'
    stop.className = 'outline'
    stop.textContent = 'Cancel'
    stop.onclick = async () => {
      stop.disabled = true
      stop.textContent = 'Cancelling…'
      await api.CancelConnection(id)
    }
    feedback.append(' Connection timeout is 8 seconds by default (up to 60 in advanced settings). ', stop)
    modal.oncancel = (e) => {
      e.preventDefault()
      stop.click()
    }
    try {
      return await request
    } finally {
      stop.remove()
      modal.oncancel = (e) => e.preventDefault()
    }
  }
  async function connect(profile: profiles.Profile, pass: string) {
    // The selected tab can be blank or offline. Fall back to the latest connection.
    const previous = live.has(selected) ? selected : ([...live.keys()].at(-1) ?? '')
    const disconnect = (await api.Settings()).DisconnectPrevious
      ? live.get(previous)?.Token
      : undefined
    const c = await pending(profile.ID, api.Connect(profile, pass, disconnect || ''))
    if (disconnect) offline(previous)
    live.set(profile.ID, c)
    modal.close()
    focus(profile.ID)
  }
  async function picker(query = '', scroll = 0, origin = '') {
    if (!list.length) return addProfile()
    const endpoints = list.map(endpointOf)
    const targets = list.map(targetOf)
    show(
      'Connections',
      `<input id="profileSearch" type="search" aria-label="Search connections" aria-controls="profiles"
 placeholder="Search by name, database or host" autocomplete="off">
 <div class="list" id="profiles">
 <p id="noMatches" class="note" role="status" hidden>No matching connections. Try another name, database or host.</p>
 ${list.map((p, i) => `<div class="row">
 <button aria-current="${p.ID === selected}" title="${h(targets[i])}">${badge(p)}
 <span><b id="profileName${i}">${h(shortName(p))}</b><small><span>${h(endpoints[i])}</span> · ${accessTag(p)}</small></span>${environmentTag(p)}</button>
 <button aria-describedby="profileName${i}">${live.has(p.ID) ? 'Disconnect…' : 'Edit…'}</button>
 <button aria-describedby="profileName${i}">Duplicate</button></div>`).join('')}</div>
 <p id="profileHint" class="note" role="status"></p>`,
    )
    const search = input('profileSearch')
    const profiles = $('profiles')
    const rows = [...profiles.querySelectorAll<HTMLElement>('.row')]
    const hint = $('profileHint')
    // Keep the search field still as the list narrows.
    profiles.style.height = profiles.scrollHeight + 'px'
    const instructions = 'Use ↑ and ↓ to move between connections. Press Enter to open.'
    let matches = rows
    function filter() {
      const term = search.value.trim().toLowerCase()
      const names: HTMLElement[] = [], others: HTMLElement[] = []
      rows.forEach((row, i) => {
        const p = list[i]
        const named = p.Alias.toLowerCase().includes(term)
        const target = targets[i]
        const byTarget = !named && target.toLowerCase().includes(term)
        row.hidden = !named && !byTarget && !p.Environment.toLowerCase().includes(term)
        if (row.hidden) return
        const endpoint = row.querySelector('small span')!
        endpoint.textContent = byTarget && !endpoints[i].toLowerCase().includes(term) ? target : endpoints[i]
        endpoint.classList.toggle('match', byTarget)
        if (named) names.push(row)
        else others.push(row)
      })
      matches = names.concat(others)
      profiles.append(...matches)
      $('noMatches').hidden = matches.length > 0
      hint.style.visibility = matches.length ? '' : 'hidden'
      hint.textContent = instructions
      profiles.scrollTop = 0
    }
    search.value = query
    search.oninput = filter
    search.onfocus = () => (hint.textContent = instructions)
    function restore(id: string) {
      const top = profiles.scrollTop
      const term = search.value
      return () => picker(term, top, id)
    }
    rows.forEach((row, i) => {
      const p = list[i]
      const [open, manage, copy] = row.querySelectorAll('button')
      row.addEventListener('focusin', () => (hint.textContent = targets[i]))
      open.onclick = () => choose(p, restore(p.ID))
      manage.onclick = () => (live.has(p.ID) ? openProfile(p, restore(p.ID)) : edit(p, true, restore(p.ID)))
      copy.onclick = () => duplicate(p, restore(p.ID))
    })
    search.onkeydown = profiles.onkeydown = (e) => {
      const enter = e.target === search && e.key === 'Enter'
      if (!enter && e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return
      e.preventDefault()
      if (enter && matches.length === 1) return matches[0].querySelector('button')!.click()
      const at = matches.findIndex((row) => row.contains(document.activeElement))
      const next = e.key !== 'ArrowUp' ? at + 1 : at < 0 ? matches.length - 1 : at - 1
      if (next < 0) search.focus()
      else matches[next]?.querySelector('button')!.focus()
    }
    $('new').hidden = false
    $('new').onclick = async () => edit(await api.NewProfile(), false, restore(''))
    if (query) filter()
    else hint.textContent = instructions
    profiles.scrollTop = scroll
    const source = rows[list.findIndex((p) => p.ID === origin)]
    if (source && !source.hidden) source.querySelector('button')!.focus({ preventScroll: true })
    else search.focus()
  }
  function edit(p: profiles.Profile, saved: boolean, back?: () => void, drafts = new Map<string, profiles.Profile>()) {
    const checked = (b: boolean) => (b ? 'checked' : '')
    const engine = engineOf(p)
    const { file, ports } = engine
    show(
      saved ? 'Edit connection' : 'New connection',
      `<form class="connectionForm" autocomplete="off">
 <div class="connectionFields">
 <div class="row muted">${icon('db')}${
   saved
     ? engine.name
     : `<select id="kind" aria-label="Engine">${Object.entries(engines)
         .map(([kind, { name }]) => `<option value="${kind}">${name}</option>`)
         .join('')}</select>`
 }<button type="button" class="push" id="advanced">Edit advanced file ↗</button></div>
 ${
   file
     ? `<div class="formFile"><label>Database file <b id="fileName"></b><input id="db" required value="${h(p.Database)}"></label>
 <button type="button" id="choose" class="outline">Choose file…</button></div>`
     : `<div class="formHost"><label>Host<input id="host" required value="${h(p.Host)}" placeholder="e.g. 127.0.0.1"></label>
 <label>${engine.portLabel}<input type="number" id="port" min="1" max="65535" required value="${p.Port}"></label></div>
 <label>${engine.databaseLabel ?? 'Database'}<input id="db" required value="${h(p.Database)}"></label>
 <div class="pair"><label>Username${engine.anonymous ? ' (if required)' : ''}<input id="user" ${engine.anonymous ? '' : 'required'} value="${h(p.Username)}"></label>
 ${passwordField(p)}</div>
 <label class="row"><input type="checkbox" id="remember" ${checked(p.Remember)}>Remember password in OS vault</label>`
 }
 <div class="pair"><label>Alias (optional)<input id="name" value="${h(p.Alias)}"></label>
 <label>Environment (optional)<select id="env"><option value="">None</option><option>Local</option><option>Test</option><option>Prod</option></select></label></div>
 </div>
 <div class="row">${file ? '' : `<label class="row"><input id="tls" type="checkbox" ${checked(p.TLS)} aria-describedby="hint">Use TLS</label>`}
 <label class="row"><input id="safe" type="checkbox" ${checked(p.Guard)} aria-describedby="hint">Read-only mode</label></div>
 <p class="note" id="hint"></p>
 <p id="feedback" aria-live="polite"></p>
 <div class="row"><button id="test" type="submit" class="outline">${icon('flask')}Test connection</button>
 ${saved ? '<button class="danger" type="button" id="remove">Delete</button>' : ''}
 <button type="submit" id="save" class="push outline">Save</button>
 <button type="submit" id="connect" class="primary">Save &amp; connect</button></div></form>`,
      back,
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
      if (file) $('fileName').textContent = databaseOf(now)
      input('name').placeholder = nameOf({
        ...now,
        Alias: '',
        Database: now.Database || (file ? 'file' : 'database'),
        Host: now.Host || 'host',
      })
      $('hint').innerHTML =
        (file || now.TLS ? '' : '<span class="danger">TLS is off. Traffic is unencrypted.</span> ') +
        (safe.checked ? 'Writes and imports are blocked.' : `<span class="danger">${h(engine.writes)}</span>`)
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
        const now = values()
        drafts.set(p.Engine, now)
        const next = kind.value
        const fields = drafts.get(next) ?? { ...(await api.NewProfile()), ...engines[next].defaults }
        if (!kind.isConnected || kind.value !== next) return
        const { ID, Alias, Environment, Guard } = now
        edit({ ...fields, ID, Engine: next, Alias, Environment, Guard, Remember: false }, false, back, drafts)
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
    if (saved) {
      $('remove').onclick = () => remove(p, picker, () => {
        show('Edit connection', '', back)
        $('body').append(form)
        $('remove').focus()
      })
    }
    onSubmit(async (action, pass) => {
      const profile = values()
      if (action === 'test') {
        const i = await pending(profile.ID, api.Test(profile, pass))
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
      if (action !== 'retry') {
        if (action === 'connect' && profile.Remember && pass) {
          await pending(profile.ID, api.Test(profile, pass))
          feedback.textContent = 'Saving…'
        }
        await api.SaveProfile(profile, pass)
        await refresh()
        const retargeted =
          p.Host !== profile.Host || p.Port !== profile.Port || p.Database !== profile.Database
        changed(profile.ID, retargeted)
        if (action === 'save') return picker()
      }
      feedback.textContent = 'Profile saved. Connecting…'
      try {
        await connect(profile, pass)
      } catch (err) {
        feedback.className = 'error'
        feedback.innerHTML = `Profile saved. Couldn’t connect — ${h(reason(err))}
          <button id="retry" class="outline" type="submit">Retry connection</button>`
      }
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
  btn('findProfile').onclick = btn('profile').onclick = () => picker()
  btn('reconnect').onclick = () => {
    const p = profile(selected)
    if (p) openProfile(p)
    else void picker()
  }
  btn('addProfile').onclick = addProfile
  return {
    ready: refresh(),
    picker: () => picker(),
    profile,
    live,
    badge,
    select(id: string) {
      selected = id
      draw()
    },
  }
}
