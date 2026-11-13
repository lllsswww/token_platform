// Tells the other tabs of this browser that the shared server session is gone.
//
// The session cookie is shared by every tab. A tab that starts without the
// one-shot `cp_land` cookie logs out on the server (bootSession, decision D1),
// which ends the session of every other tab as well. Without a signal those
// tabs only find out at their next request. The starting tab calls
// announceLogout() just BEFORE it calls api.logout(); the others clear their
// session and show the login page right away.

const CHANNEL_NAME = 'cp-session'
const TAB_ID = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`

let channel = null

function open() {
  if (channel) return channel
  if (typeof BroadcastChannel === 'undefined') return null
  try {
    channel = new BroadcastChannel(CHANNEL_NAME)
  } catch {
    channel = null
  }
  return channel
}

// announceLogout never throws; a browser without BroadcastChannel simply
// falls back to the next request answering 401.
export function announceLogout(reason = 'other_tab') {
  const ch = open()
  if (!ch) return false
  try {
    ch.postMessage({ type: 'logout', reason, from: TAB_ID })
    return true
  } catch {
    return false
  }
}

// listenLogout calls handler(reason) for a logout announced by ANOTHER tab.
// Returns a function that stops listening.
export function listenLogout(handler) {
  const ch = open()
  if (!ch) return () => {}
  const onMessage = (ev) => {
    const msg = ev?.data
    if (!msg || msg.type !== 'logout' || msg.from === TAB_ID) return
    handler(typeof msg.reason === 'string' && msg.reason ? msg.reason : 'other_tab')
  }
  ch.addEventListener('message', onMessage)
  return () => ch.removeEventListener('message', onMessage)
}

// Tests only.
export function resetChannelForTests() {
  if (channel) {
    try {
      channel.close()
    } catch {
      /* ignore */
    }
  }
  channel = null
}

export const currentTabId = TAB_ID
