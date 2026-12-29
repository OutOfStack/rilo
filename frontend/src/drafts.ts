import type { EditorState } from '@codemirror/state'
import * as api from './api'
import type { app } from './api'
import { Application, Events } from '@wailsio/runtime'
import { $, btn, escape as h, input, modal, reason, setTheme, show } from './ui'

interface DraftTab {
  id: string
  profileID: string
  title: string
  /** The title is not a number that Rilo gave. */
  named: boolean
  state: EditorState
}

const pending = new Set<DraftTab>()
let saving: Promise<void> | undefined
let abandoned = false
const status = $('saveState')
// Start from the clock so numbers keep rising after the page reloads.
let call = Date.now()
const setDirty = (dirty: boolean) => api.DraftsDirty(dirty, ++call)

export function changed(tab: DraftTab) {
  if (!tab.profileID) return
  if (!pending.size || abandoned) {
    abandoned = false
    void setDirty(true)
    status.textContent = 'Unsaved'
  }
  pending.add(tab)
}

async function writeDrafts() {
  const errors: unknown[] = []
  for (const t of pending) {
    const { doc } = t.state,
      draft = draftOf(t)
    try {
      await api.SaveDraft(draft)
      if (t.state.doc === doc && (!t.named || t.title === draft.Title)) pending.delete(t)
    } catch (err) {
      // One unwritable file must not keep the other tabs from being saved.
      errors.push(err)
    }
  }
  if (!pending.size) await setDirty(false)
  if (errors.length) throw errors[0]
  status.textContent = pending.size ? 'Unsaved' : ''
}

function flush() {
  if (!saving && pending.size) {
    status.textContent = 'Saving…'
    status.title = ''
    saving = writeDrafts()
      .catch((err) => {
        status.textContent = 'Autosave failed'
        status.title = reason(err)
        throw err
      })
      .finally(() => {
        saving = undefined
      })
  }
  return saving
}

setInterval(() => {
  void flush()?.catch(() => {})
}, 3 * 60_000)
Events.On('flush-drafts', async () => {
  try {
    do {
      await flush()
    } while (pending.size)
  } catch (err) {
    show(
      'SQL drafts could not be saved',
      `<p class="error">${h(reason(err))}</p><p>Close this message to keep working, or quit and lose the unsaved SQL.</p><button id="abandon" class="outline danger push">Quit without saving</button>`,
    )
    $('abandon').onclick = async () => {
      modal.close()
      abandoned = true
      await setDirty(false)
      void Application.Quit()
    }
    return
  }
  void Application.Quit()
})

const draftOf = (t: DraftTab): app.Draft => ({
  ID: t.id,
  ProfileID: t.profileID,
  Title: t.named ? t.title : '',
  SQL: t.state.doc.toString(),
  Closed: 0,
})

/** Moves the text of a closing tab to the closed ones, or deletes it. */
export async function close(t: DraftTab, keep: boolean) {
  // Keep the periodic writer from recreating the file.
  const dirty = pending.delete(t)
  try {
    await saving?.catch(() => {})
    if (keep) await api.CloseDraft(draftOf(t))
    else await api.DeleteDraft(t.id, t.profileID)
  } catch (err) {
    if (dirty) changed(t)
    throw err
  }
  if (!pending.size) {
    status.textContent = ''
    await setDirty(false)
  }
}

export async function settings(tabs: DraftTab[], manage: () => void) {
  const prefs = await api.Settings()
  const old = prefs.DraftFolder
  show(
    'Settings',
    `<form>
 <label>Theme<select id="theme"><option value="">System</option><option value="light">Light</option><option value="dark">Dark</option></select></label>
 <div class="row"><strong>SQL autosave folder</strong><button class="outline push" id="folder" type="button">Choose folder…</button></div>
 <p class="target" id="folderPath"></p>
 <p class="note">Rilo saves editor text as plain .sql files every three minutes and before quitting. Closed tabs stay in its closed folder until you delete them. Changing folders copies open and closed tabs and leaves previous files in place.</p>
 <label class="row"><input type="checkbox" id="disconnectPrevious">Disconnect the previous database when connecting to another</label>
 <p class="note">Open tabs stay available. Running queries and transactions prevent automatic disconnect. Set idle_timeout_minutes in each connection’s advanced file (30 by default, 0 to disable).</p>
 <div class="row"><button id="manage" type="button" class="outline">Manage connections</button><button type="submit" class="primary push" id="applySettings">Save settings</button></div></form>`,
  )
  input('theme').value = prefs.Theme
  $('folderPath').textContent = old
  input('disconnectPrevious').checked = prefs.DisconnectPrevious
  $('manage').onclick = manage
  $('folder').onclick = async () => {
    const dir = await api.ChooseDraftFolder()
    if (dir) {
      prefs.DraftFolder = dir
      $('folderPath').textContent = dir
    }
  }
  document.querySelector('form')!.onsubmit = async (e) => {
    e.preventDefault()
    const apply = btn('applySettings')
    apply.disabled = true
    try {
      prefs.DisconnectPrevious = input('disconnectPrevious').checked
      prefs.Theme = input('theme').value
      await api.SaveSettings(prefs)
      setTheme(prefs.Theme)
      if (old !== prefs.DraftFolder) {
        await saving?.catch(() => {})
        tabs.forEach(changed)
        await flush()
      }
      modal.close()
    } finally {
      apply.disabled = false
    }
  }
}
