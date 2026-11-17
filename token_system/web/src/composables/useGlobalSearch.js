import { reactive } from 'vue'

// Open / closed state of the Ctrl+K quick search, shared by the sidebar button,
// the keyboard shortcut and the dialog itself.
export const searchState = reactive({ open: false })

export function openSearch() {
  searchState.open = true
}

export function closeSearch() {
  searchState.open = false
}

export function toggleSearch() {
  searchState.open = !searchState.open
}

// Ctrl+K (Cmd+K on a Mac). It works while a text box has the focus, which is
// when people reach for it, and it takes the key away from the browser (Ctrl+K
// focuses the address bar in some browsers). `enabled` is asked at press time,
// so the shortcut follows the sign-in state without being installed again.
export function installSearchShortcut(enabled = () => true, target = window) {
  function onKey(ev) {
    if (!(ev.ctrlKey || ev.metaKey) || ev.altKey || ev.shiftKey) return
    if (String(ev.key).toLowerCase() !== 'k') return
    if (!enabled()) return
    ev.preventDefault()
    toggleSearch()
  }
  target.addEventListener('keydown', onKey)
  return () => target.removeEventListener('keydown', onKey)
}
