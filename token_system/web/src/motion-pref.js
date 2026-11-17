// "界面动效" setting (batch 4C). The ambient background is a login-page and
// portal-home decoration; the console is a dense operations tool, so it starts
// off there. The user can force it on or off.
//
//   auto  login pages and the customer portal's home only (default)
//   on    every page
//   off   never
//
// The operating system's "reduce motion" setting always wins.
//
// This is a display preference, not session data: it lives in localStorage and
// has nothing to do with the sign-in state (D1 is unaffected).

export const MOTION_KEY = 'cp-motion'
export const MOTION_PREFS = ['auto', 'on', 'off']
export const MOTION_LABELS = { auto: '默认', on: '始终开启', off: '关闭' }

export function normalizeMotionPref(value) {
  return MOTION_PREFS.includes(value) ? value : 'auto'
}

function defaultStorage() {
  try {
    return window.localStorage
  } catch {
    return null
  }
}

export function readMotionPref(storage = defaultStorage()) {
  try {
    return normalizeMotionPref(storage?.getItem(MOTION_KEY))
  } catch {
    return 'auto'
  }
}

export function writeMotionPref(pref, storage = defaultStorage()) {
  const next = normalizeMotionPref(pref)
  try {
    if (next === 'auto') storage?.removeItem(MOTION_KEY)
    else storage?.setItem(MOTION_KEY, next)
  } catch {
    /* private mode: the choice just lasts until the page is closed */
  }
  return next
}

// ambientWanted: should the background be rendered at all?
//   authPage    - login / public pages
//   portalHome  - the customer portal's home page
export function ambientWanted({ pref = 'auto', reduced = false, authPage = false, portalHome = false } = {}) {
  if (reduced) return false
  const p = normalizeMotionPref(pref)
  if (p === 'off') return false
  if (p === 'on') return true
  return !!authPage || !!portalHome
}
