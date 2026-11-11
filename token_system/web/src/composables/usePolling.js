import { getCurrentInstance, onMounted, onUnmounted } from 'vue'

export const MAX_BACKOFF_MS = 60000

// createPoller is the framework-free core (unit tested). It calls fn, waits,
// calls it again, and:
//   - pauses while the tab is hidden (whenVisible) and calls fn once right away
//     when the tab comes back, so the screen is fresh;
//   - after each failure doubles the wait, up to maxInterval, and goes back to
//     `interval` after the first success. fn fails by throwing or rejecting.
//   - never runs two calls at once: the next wait starts after fn settles.
export function createPoller(fn, options = {}) {
  const interval = options.interval ?? 8000
  const whenVisible = options.whenVisible !== false
  const backoff = options.backoff !== false
  const maxInterval = options.maxInterval ?? MAX_BACKOFF_MS
  const immediate = options.immediate === true

  let timer = null
  let running = false
  let inFlight = false
  let failures = 0
  let listening = false

  const hidden = () => whenVisible && typeof document !== 'undefined' && document.hidden === true

  function delay() {
    if (!backoff || failures === 0) return interval
    return Math.min(interval * 2 ** failures, Math.max(maxInterval, interval))
  }

  function clear() {
    if (timer !== null) {
      clearTimeout(timer)
      timer = null
    }
  }

  function schedule() {
    clear()
    if (!running || hidden()) return
    timer = setTimeout(tick, delay())
  }

  async function tick() {
    timer = null
    if (!running) return
    if (hidden()) return // resumed by visibilitychange
    if (inFlight) return schedule()
    inFlight = true
    try {
      await fn()
      failures = 0
    } catch (e) {
      // a request cancelled by a route change says nothing about the server
      if (e?.aborted !== true) failures += 1
    } finally {
      inFlight = false
    }
    schedule()
  }

  function onVisibility() {
    if (!running) return
    if (hidden()) {
      clear()
    } else {
      clear()
      tick()
    }
  }

  return {
    start() {
      if (running) return
      running = true
      failures = 0
      if (whenVisible && typeof document !== 'undefined' && !listening) {
        document.addEventListener('visibilitychange', onVisibility)
        listening = true
      }
      if (immediate && !hidden()) tick()
      else schedule()
    },
    stop() {
      running = false
      clear()
      if (listening) {
        document.removeEventListener('visibilitychange', onVisibility)
        listening = false
      }
    },
    // run now (after the user pressed refresh, or a mutation) and restart the wait
    trigger() {
      if (!running) return
      clear()
      tick()
    },
    get running() {
      return running
    },
    get failures() {
      return failures
    },
    get nextDelay() {
      return delay()
    },
  }
}

// Most pages catch their own load errors into an `error` ref, so fn never
// throws and the poller would not back off. failWhen turns "the page ended up
// with an error" into a failure the poller can see:
//   usePolling(failWhen(refresh, () => !!error.value))
export function failWhen(fn, hasFailed) {
  return async () => {
    await fn()
    if (hasFailed()) throw new Error('poll failed')
  }
}

// usePolling ties a poller to a component: it starts on mount and stops on
// unmount. The page keeps doing its own first load; the first poll happens one
// `interval` later unless `immediate` is true.
//
//   const poll = usePolling(refresh, { interval: 8000 })
//   // poll.trigger() after an action; poll.stop() / poll.start() to pause by state
export function usePolling(fn, options = {}) {
  const poller = createPoller(fn, options)
  if (getCurrentInstance()) {
    if (options.autoStart !== false) onMounted(() => poller.start())
    onUnmounted(() => poller.stop())
  }
  return poller
}
