import { START_LOCATION } from 'vue-router'
import { api } from './api'
import { session, clearSession, loginPath } from './auth'
import { listenLogout } from './session-channel'

// Where the router guard sends a visitor without a session. `redirect` keeps
// the full path (with its query string) so Login.vue can come back to it.
// The first navigation of a page load gets reason=refresh: with no session
// there, the page was refreshed or opened anew (decision D1).
export function guardLoginRedirect(to, from) {
  const query = { redirect: to.fullPath }
  if (from === START_LOCATION) query.reason = 'refresh'
  return { path: loginPath(), query }
}

// The login page carries the phone number in its URL while the visitor moves between its
// views (phone, code, password, sign-up). A page load is not such a move: after a refresh or
// a re-opened tab the number must not come back, so the first navigation of a page load
// returns the same login URL without `phone`. Later in-page navigation keeps it.
export function dropPhoneOnLoad(to, from) {
  if (from !== START_LOCATION || !to.meta?.login) return null
  if (!Object.prototype.hasOwnProperty.call(to.query, 'phone')) return null
  const query = { ...to.query }
  delete query.phone
  return { path: to.path, query, hash: to.hash, replace: true }
}

// Leave the current page for the login page, remembering where we were.
export function goToLogin(router, reason, extraQuery = {}) {
  const cur = router.currentRoute.value
  const dest = loginPath()
  if (cur.path === dest) return Promise.resolve()
  const query = { ...extraQuery }
  if (reason) query.reason = reason
  if (!cur.meta?.public && cur.fullPath && cur.fullPath !== '/' && !query.redirect && !query.error) {
    query.redirect = cur.fullPath
  }
  return router.replace({ path: dest, query })
}

function endLocal() {
  clearSession()
  session.loaded = true
}

// Idle timeout: end the session on the server too, then show the login page.
export async function expireIdleSession(router) {
  if (!session.user) return
  const where = router.currentRoute.value
  endLocal() // first, so a late 401 cannot overwrite the reason
  try {
    await api.logout()
  } catch {
    /* the session is gone locally either way */
  }
  const dest = loginPath()
  if (router.currentRoute.value.path === dest) return
  const query = { reason: 'idle' }
  if (!where.meta?.public && where.fullPath && where.fullPath !== '/') query.redirect = where.fullPath
  await router.replace({ path: dest, query })
}

// The two global reasons a session ends under the page's feet: the server
// says 401, or another tab of this browser ended the shared session.
export function installSessionFlow(router) {
  const onUnauthorized = (ev) => {
    // already logged out (a late response, or this is the login page): nothing to end
    if (!session.user && router.currentRoute.value.meta?.public) return
    const code = ev?.detail
    endLocal()
    if (code === 'ACCOUNT_DISABLED') {
      goToLogin(router, '', { error: 'account_disabled' })
      return
    }
    // MEMBER_PENDING keeps the old behaviour (plain login page, no reason)
    goToLogin(router, code === 'MEMBER_PENDING' ? '' : 'expired')
  }
  window.addEventListener('cp:unauthorized', onUnauthorized)

  const stopListening = listenLogout((reason) => {
    // nothing to end on a tab that is not signed in (e.g. the login page)
    if (!session.user) return
    endLocal()
    goToLogin(router, reason)
  })

  return () => {
    window.removeEventListener('cp:unauthorized', onUnauthorized)
    stopListening()
  }
}
