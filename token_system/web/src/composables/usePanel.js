import { reactive } from 'vue'

// usePanel is the state of one dashboard panel: it loads on its own, fails on
// its own and retries on its own, so one broken request never hides the rest of
// the page (batch 4B).
//
//   const users = usePanel(() => api.usageSummary(qs), { enabled: () => hasCap('usage.read') })
//   users.status   'idle' | 'loading' | 'ok' | 'error'
//   users.data     the last successful result (kept while a refresh fails)
//   users.loaded   true once any load succeeded
//   users.error    message of the last failure ('' when none)
//   users.load()   (re)load; { silent: true } keeps the content on screen
//   users.reset()  forget the content (the question changed)
//
// Only the newest load may write the state, so a slow answer to a request the
// user has already replaced (a range switch, a retry) is dropped. A request
// that the router cancelled leaves the state as it was.
export function usePanel(loader, options = {}) {
  const enabled = options.enabled ?? true
  const isEnabled = () => (typeof enabled === 'function' ? enabled() : enabled !== false)
  let seq = 0

  const panel = reactive({
    status: 'idle',
    data: options.initial ?? null,
    loaded: false,
    error: '',
    async load(opts = {}) {
      if (!isEnabled()) return panel.data
      const mine = ++seq
      if (!opts.silent || !panel.loaded) panel.status = 'loading'
      try {
        const data = await loader()
        if (mine !== seq) return panel.data
        panel.data = data
        panel.loaded = true
        panel.error = ''
        panel.status = 'ok'
        return data
      } catch (e) {
        if (mine !== seq) return panel.data
        if (e?.aborted === true) {
          panel.status = panel.loaded ? 'ok' : 'idle'
          return panel.data
        }
        panel.error = e?.message || '加载失败'
        panel.status = 'error'
        return panel.data
      }
    },
    // reset forgets the content (and drops any answer still on its way), for a
    // panel whose question changed, so old numbers are not shown under a new title.
    reset() {
      seq += 1
      panel.status = 'idle'
      panel.data = options.initial ?? null
      panel.loaded = false
      panel.error = ''
    },
  })
  return panel
}
