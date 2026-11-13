// Idle timeout (decision D5: off by default, configurable).
//
// VITE_IDLE_TIMEOUT_MIN is read when the front end is built. 0, empty or a
// non-number means "never time out". When it is a positive number of minutes
// the user is logged out after that long without a mouse, keyboard or touch
// action or a route change. Background polling is not an action (it fires no
// DOM event), so it cannot keep a session alive. Shortly before the deadline a
// countdown dialog offers "keep using".
//
// This is independent of the server's SESSION_TTL: the page can stay open
// forever, but the session still ends when SESSION_TTL does.

export const IDLE_WARN_MS = 60000

// idleTimeoutMinutes turns the raw build-time value into whole minutes; 0 = off.
export function idleTimeoutMinutes(raw = import.meta.env?.VITE_IDLE_TIMEOUT_MIN) {
  const n = Number(raw)
  if (raw === undefined || raw === null || raw === '' || !Number.isFinite(n) || n < 1) return 0
  return Math.floor(n)
}

// createIdleTimer is the framework-free core. Time comes from Date.now() and
// setTimeout, so fake timers drive it in tests.
//
//   activity()  something the user did; ignored while the countdown shows
//   keepAlive() the user pressed "keep using"; resets and closes the countdown
//   poke()      re-check now (the tab became visible again, the laptop woke up)
//
// The countdown lasts warnMs, but never more than half of timeoutMs, so a very
// short timeout (1 minute) still has an idle stretch that activity can reset.
export function createIdleTimer({ timeoutMs, warnMs = IDLE_WARN_MS, onWarn, onTick, onResume, onTimeout }) {
  const warn = Math.max(0, Math.min(warnMs, Math.floor(timeoutMs / 2)))
  let last = 0
  let timer = null
  let warning = false
  let running = false

  function clear() {
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
  }

  function check() {
    timer = null
    if (!running) return
    const idle = Date.now() - last
    if (idle >= timeoutMs) {
      running = false
      warning = false
      onTimeout?.()
      return
    }
    if (idle >= timeoutMs - warn) {
      const remaining = timeoutMs - idle
      if (!warning) {
        warning = true
        onWarn?.(remaining)
      }
      onTick?.(remaining)
      timer = setTimeout(check, Math.min(1000, remaining))
      return
    }
    timer = setTimeout(check, timeoutMs - warn - idle)
  }

  return {
    start() {
      clear()
      running = true
      warning = false
      last = Date.now()
      check()
    },
    stop() {
      clear()
      running = false
      warning = false
    },
    activity() {
      if (!running || warning) return
      last = Date.now()
    },
    keepAlive() {
      if (!running) return
      const wasWarning = warning
      warning = false
      last = Date.now()
      clear()
      check()
      if (wasWarning) onResume?.()
    },
    poke() {
      if (!running) return
      clear()
      check()
    },
    get warning() {
      return warning
    },
    get running() {
      return running
    },
  }
}
