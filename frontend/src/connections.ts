import * as api from '../wailsjs/go/app/App'
import type { profiles, app } from '../wailsjs/go/models'
import { $, btn, input, icon, escape as h, modal, show } from './ui'

export function connections(
  connected: (p: profiles.Profile, c: app.Connection) => void,
  reset: () => void,
) {
  let active: profiles.Profile | undefined
  let token = ''
  async function picker() {
    if (active) {
      show(
        'Connected to ' + active.Alias,
        `<p class="target">${h(active.Username)} @ ${h(active.Host)}:${active.Port} / ${h(active.Database)}</p>
 <p>Disconnect to switch or edit connections. This closes all SQL tabs and discards their text. Finish any open transactions first.</p>
 <div class="row"><button id="leave" class="outline danger push">Disconnect and close tabs</button></div>`,
      )
      $('leave').onclick = async () => {
        await api.Disconnect(token, false)
        active = undefined
        reset()
        await picker()
      }
      return
    }
    const list = await api.Profiles()
    if (!list.length) {
      edit(await api.NewProfile(), false)
      return
    }
    show(
      'Connections',
      `<div class="list">${list.map((p) => `<div class="row"><button>${icon('db')}<b>${h(p.Alias)}</b><small>${h(p.Database)} · ${h(p.Environment)}</small></button><button>Duplicate</button></div>`).join('')}</div>
 <button id="new" class="primary push">${icon('plus')}New connection</button>`,
    )
    document.querySelectorAll<HTMLElement>('.list .row').forEach((row, i) => {
      const [open, copy] = row.querySelectorAll('button')
      open.onclick = () => edit(list[i], true)
      copy.onclick = async () =>
        edit(
          {
            ...list[i],
            ID: (await api.NewProfile()).ID,
            Remember: false,
            Alias: list[i].Alias + ' copy',
          },
          false,
        )
    })
    $('new').onclick = async () => edit(await api.NewProfile(), false)
  }
  function edit(p: profiles.Profile, saved: boolean) {
    const checked = (b: boolean) => (b ? 'checked' : '')
    show(
      saved ? 'Edit connection' : 'New connection',
      `<form autocomplete="off">
 <div class="row muted">${icon('db')}PostgreSQL<button type="button" class="push" id="advanced">Edit advanced file ↗</button></div>
 <div class="pair"><label>Alias<input id="name" required value="${h(p.Alias)}" placeholder="Local inventory"></label>
 <label>Environment<select id="env" required><option value="" disabled>Choose…</option><option>Local</option><option>Test</option><option>Prod</option></select></label></div>
 <div class="formHost"><label>Host<input id="host" required value="${h(p.Host)}" placeholder="127.0.0.1"></label>
 <label>Port<input type="number" id="port" min="1" max="65535" required value="${p.Port}"></label></div>
 <div class="pair"><label>Database<input id="db" required value="${h(p.Database)}"></label><label>Username<input id="user" required value="${h(p.Username)}"></label></div>
 <label>Password<input type="password" id="password" autocomplete="off" placeholder="${p.Remember ? 'Saved in OS vault' : ''}"></label>
 <label class="row"><input type="checkbox" id="remember" ${checked(p.Remember)}>Remember password in OS vault</label>
 <div class="row"><label class="row"><input id="tls" type="checkbox" ${checked(p.TLS)}>Verify TLS</label>
 <label class="row"><input id="safe" type="checkbox" ${checked(p.Guard)}>Write guard</label></div>
 <p class="note" id="hint"></p>
 <p id="feedback" aria-live="polite"></p>
 <div class="row"><button id="test" type="submit" class="outline">${icon('flask')}Test connection</button>
 ${saved ? '<button class="danger" type="button" id="remove">Delete</button>' : ''}
 <button type="submit" id="save" class="push outline">Save</button>
 <button type="submit" id="connect" class="primary">Save &amp; connect</button></div></form>`,
    )
    const env = $('env') as HTMLSelectElement,
      safe = input('safe'),
      tls = input('tls'),
      feedback = $('feedback')
    env.value = p.Environment
    function lock() {
      safe.disabled = env.value === 'Prod'
      tls.disabled = env.value !== 'Local'
    }
    function rules() {
      lock()
      if (safe.disabled) safe.checked = true
      if (tls.disabled) tls.checked = true
      $('hint').textContent =
        (!tls.checked ? 'Plaintext requires a loopback IP such as 127.0.0.1. ' : '') +
        (safe.checked
          ? 'Write guard runs one read at a time in a read-only transaction.'
          : 'Writes enabled. Statements outside a transaction commit automatically.')
      feedback.textContent = ''
    }
    const form = document.querySelector('form')!
    form.oninput = rules
    rules()
    $('advanced').onclick = () => api.EditAdvanced(p.ID)
    if (saved)
      $('remove').onclick = () => {
        show(
          'Delete ' + p.Alias + '?',
          '<p>The profile and saved password will be deleted. Any advanced file will remain.</p><button class="outline danger push" id="delete">Delete connection</button>',
        )
        $('delete').onclick = async () => {
          await api.DeleteProfile(p.ID)
          await picker()
        }
      }
    form.onsubmit = async (e) => {
      e.preventDefault()
      const action = e.submitter?.id
      const profile = {
        ID: p.ID,
        Alias: input('name').value.trim(),
        Environment: env.value,
        Host: input('host').value.trim(),
        Port: input('port').valueAsNumber,
        Database: input('db').value,
        Username: input('user').value,
        Remember: input('remember').checked,
        Guard: safe.checked,
        TLS: tls.checked,
      }
      const pass = input('password').value
      const controls = document.querySelectorAll<
        HTMLInputElement | HTMLButtonElement | HTMLSelectElement
      >('dialog input,dialog select,dialog button')
      controls.forEach((c) => (c.disabled = true))
      modal.oncancel = (e) => e.preventDefault()
      feedback.className = 'notice'
      feedback.textContent =
        action === 'connect' ? 'Connecting…' : action === 'save' ? 'Saving…' : 'Testing…'
      try {
        if (action === 'test') {
          const i = await api.Test(profile, pass)
          feedback.textContent =
            'Connected · PostgreSQL ' +
            i.Version +
            ' · ' +
            i.Database +
            ' as ' +
            i.User +
            ' · ' +
            i.Latency +
            ' ms'
          return
        }
        await api.SaveProfile(profile, pass)
        if (action === 'save') {
          await picker()
          return
        }
        const c = await api.Connect(profile, pass)
        token = c.Token
        active = profile
        modal.close()
        connected(profile, c)
      } catch (err) {
        feedback.className = 'error'
        feedback.textContent = String(err)
      } finally {
        modal.oncancel = null
        controls.forEach((c) => (c.disabled = false))
        lock()
      }
    }
    input(saved ? 'password' : 'name').focus()
  }
  btn('profile').onclick = btn('settings').onclick = picker
  return picker
}
