import { Events, Window } from '@wailsio/runtime'

export const $ = (id: string) => document.getElementById(id)!
export const btn = (id: string) => $(id) as HTMLButtonElement
export const input = (id: string) => $(id) as HTMLInputElement
export const escape = (s: string) =>
  s
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
const paths: Record<string, string> = {
  db: 'M4 5a8 3 0 1 0 16 0 8 3 0 1 0-16 0v14a8 3 0 0 0 16 0V5 M4 12a8 3 0 0 0 16 0',
  down: 'm6 9 6 6 6-6',
  up: 'm6 15 6-6 6 6',
  right: 'm9 6 6 6-6 6',
  left: 'm15 6-6 6 6 6',
  lock: 'M5 10h14v11H5z M8 10V7a4 4 0 0 1 8 0v3 M12 14v3',
  activity: 'M2 12h5l3-9 4 18 3-9h5',
  settings:
    'M4 7h3m4 0h9M4 17h9m4 0h3 M7 7a2 2 0 1 0 4 0 2 2 0 1 0-4 0M13 17a2 2 0 1 0 4 0 2 2 0 1 0-4 0',
  search: 'M3 10a7 7 0 1 0 14 0 7 7 0 1 0-14 0m12 5 6 6',
  fold: 'm7 4 5 5 5-5M7 20l5-5 5 5',
  table: 'M3 4h18v16H3z M3 9h18M3 14.5h18M9 9v11',
  V: 'M2 12Q12 -3 22 12 12 27 2 12Z M9 12a3 3 0 1 0 6 0 3 3 0 1 0-6 0',
  MV: 'M2 8 12 3 22 8 12 13Z M2 12 12 17 22 12 M2 16 12 21 22 16',
  key: 'M4 15.5a4.5 4.5 0 1 0 9 0 4.5 4.5 0 1 0-9 0M11.7 12.3 20 4m-4 4 3 3',
  code: 'm7 7-5 5 5 5m10-10 5 5-5 5M14 4l-4 16',
  play: 'M5 3 20 12 5 21Z',
  x: 'm6 6 12 12M6 18 18 6',
  minimize: 'M5 12h14',
  maximize: 'M6 6h12v12H6z',
  restore: 'M5 9h10v10H5zM9 9V5h10v10h-4',
  history: 'M4 4v5h5 M4.5 9a8.5 8.5 0 1 1-1 4 M12 8v4.5l3 2',
  plus: 'M4 12h16M12 4v16',
  download: 'M4 16v4h16v-4M12 3v12m-5-5 5 5 5-5',
  flask: 'M9 3h6m-5 0v6L4 20h16L14 9V3M8 14h8',
}
export const icon = (name: string) =>
  '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="' + paths[name] + '"/></svg>'
document
  .querySelectorAll<HTMLElement>('[data-i]')
  .forEach((el) => (el.innerHTML = icon(el.dataset.i!)))
const key = /Mac/.test(navigator.platform) ? '⌘' : 'Ctrl+'
$('findkey').textContent = key + 'P'
$('runkey').textContent = key + '↵'

const windowButtons = $('windowButtons')
if (/Win/.test(navigator.platform)) {
  document.body.classList.add('frameless')
  windowButtons.hidden = false
  $('minimize').onclick = () => Window.Minimise()
  $('maximize').onclick = () => Window.ToggleMaximise()
  $('closeWindow').onclick = () => Window.Close()
  for (const [event, name, label] of [
    [Events.Types.Common.WindowMaximise, 'restore', 'Restore'],
    [Events.Types.Common.WindowRestore, 'maximize', 'Maximize'],
  ])
    Events.On(event, () => {
      $('maximize').innerHTML = icon(name)
      $('maximize').ariaLabel = label
    })
}

/** Applies "light", "dark" or "" for the system's theme. */
export function setTheme(theme: string) {
  document.documentElement.style.colorScheme = theme
  // theme.js reads the address again if the page reloads.
  history.replaceState(null, '', '?theme=' + theme)
  paintWindow()
}
// The window shows its own background at the edges while it is resized.
function paintWindow() {
  const [r, g, b] = getComputedStyle(document.body).backgroundColor.match(/\d+/g)!.map(Number)
  void Window.SetBackgroundColour(r, g, b, 255)
}
matchMedia('(prefers-color-scheme: dark)').onchange = paintWindow

export const modal = $('modal') as HTMLDialogElement
export function show(title: string, html: string) {
  $('actions').hidePopover()
  $('heading').textContent = title
  $('body').innerHTML = html
  if (!modal.open) modal.showModal()
  // An open dialog blocks everything outside it.
  modal.append(windowButtons)
}
$('dismiss').onclick = () => modal.close()
modal.onclose = () => {
  // A new dialog can already be open here.
  if (modal.open) return
  document.body.append(windowButtons)
  $('body').replaceChildren()
}
/** Opens a menu at the pointer, at the focused element after Shift+F10 or the menu key, or at another place. */
export function openMenu(
  menu: HTMLElement,
  e: Event,
  at: { clientX: number; clientY: number } = e as MouseEvent,
) {
  e.preventDefault()
  menu.onclick = () => menu.hidePopover()
  menu.showPopover()
  menu.style.left = Math.min(innerWidth - menu.offsetWidth - 10, at.clientX) + 'px'
  menu.style.top = Math.min(innerHeight - menu.offsetHeight - 10, at.clientY) + 'px'
  menu.querySelector<HTMLElement>('button:enabled:not([hidden])')!.focus()
}
// The handlers of these menus would keep closed tabs and old results in memory.
for (const menu of [$('tabMenu'), $('cellMenu')])
  menu.ontoggle = (e) => {
    if (e.newState === 'closed')
      for (const button of menu.querySelectorAll('button')) button.onclick = null
  }
// Drop the error class that String() puts before the message.
export const reason = (err: unknown) => (err instanceof Error ? err.message : String(err))
window.onunhandledrejection = (e) => {
  const msg = document.createElement('p')
  msg.className = 'error'
  msg.textContent = reason(e.reason)
  if (!modal.open) show('Request failed', '')
  $('body').append(msg)
}

const split = $('resultSplit')
function resizeResults(percent: number) {
  const height = Math.max(20, Math.min(80, percent))
  const style = split.parentElement!.style
  style.setProperty('--sql-height', 100 - height + 'fr')
  style.setProperty('--results-height', height + 'fr')
  split.setAttribute('aria-valuenow', String(Math.round(height)))
}
split.onpointerdown = (e) => {
  if (e.button !== 0 || !e.isPrimary) return
  split.setPointerCapture(e.pointerId)
  const start = $('grid').getBoundingClientRect().height
  const total = start + $('editor').getBoundingClientRect().height
  split.onpointermove = (move) => {
    if (move.pointerId === e.pointerId)
      resizeResults(((start + e.clientY - move.clientY) * 100) / total)
  }
}
split.onlostpointercapture = () => (split.onpointermove = null)
split.onkeydown = (e) => {
  if (e.key !== 'ArrowUp' && e.key !== 'ArrowDown') return
  e.preventDefault()
  resizeResults(Number(split.getAttribute('aria-valuenow')) + (e.key === 'ArrowUp' ? 5 : -5))
}
split.ondblclick = () => resizeResults(60)
/** Shows or hides the results. Their bar stays, and so does the height they had. */
export function showResults(visible: boolean) {
  split.hidden = $('grid').hidden = !visible
  const toggle = btn('toggleResults')
  toggle.innerHTML = icon(visible ? 'down' : 'up')
  toggle.ariaLabel = toggle.title = visible ? 'Hide results' : 'Show results'
}
btn('toggleResults').onclick = () => showResults(!!$('grid').hidden)
