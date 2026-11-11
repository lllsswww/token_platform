import { api } from './api'
import { session, applyIdentity, clearSession, takeLandCookie } from './auth'

// Session start-up policy (decision D1, a compliance requirement):
//
//   * no one-shot `cp_land` cookie  -> log out on the server and clear the local
//     session, so a refresh or a new tab always lands on the login page;
//   * `cp_land` present (SSO landing) -> restore the session from /auth/me.
//
// Do not "improve" this into restoring sessions by default.
export async function bootSession() {
  const landed = takeLandCookie()
  if (landed) {
    try {
      applyIdentity(await api.me())
    } catch {
      clearSession()
    }
  } else {
    try {
      await api.logout()
    } catch {
      /* drop any cookie the browser still holds */
    }
    clearSession()
  }
  session.loaded = true
}

let bootPromise = null

export async function ensureSession() {
  if (session.loaded) return
  if (!bootPromise) bootPromise = bootSession()
  await bootPromise
}

// Tests only: forget the memoised start-up.
export function resetBootForTests() {
  bootPromise = null
}
