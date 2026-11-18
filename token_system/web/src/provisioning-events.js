// Server-sent events for the provisioning page. The stream tails job status.
// When it cannot be opened, or it drops, the page goes back to its 8s poll.
// This is not the cluster agent's long poll.

export const PROVISION_EVENTS_PATH = '/api/v1/provisioning/events'
export const PROVISION_SSE_RETRY_MS = 8000

// latestUpdatedAt is the newest updated_at already on screen. Passing it as
// since means a change that landed after the list was fetched is still pushed,
// and rows the page already shows are not replayed.
export function latestUpdatedAt(items) {
  let best = ''
  let bestMs = -Infinity
  for (const row of items || []) {
    const raw = row?.updated_at
    if (!raw) continue
    const ms = Date.parse(raw)
    if (Number.isNaN(ms)) continue
    if (ms >= bestMs) {
      bestMs = ms
      best = raw
    }
  }
  return best
}

export function provisioningEventsPath(items) {
  const since = latestUpdatedAt(items)
  if (!since) return PROVISION_EVENTS_PATH
  return PROVISION_EVENTS_PATH + '?since=' + encodeURIComponent(since)
}

// takeSSEEvents splits a text buffer into complete SSE frames. A trailing
// partial frame is returned as rest. Comment lines (": ping") are ignored.
export function takeSSEEvents(buffer) {
  const events = []
  let rest = String(buffer).replace(/\r\n/g, '\n')
  while (true) {
    const idx = rest.indexOf('\n\n')
    if (idx < 0) break
    const block = rest.slice(0, idx)
    rest = rest.slice(idx + 2)
    const ev = parseSSEBlock(block)
    if (ev) events.push(ev)
  }
  return { events, rest }
}

function parseSSEBlock(block) {
  let event = 'message'
  const data = []
  for (const line of block.split('\n')) {
    if (!line || line.startsWith(':')) continue
    if (line.startsWith('event:')) event = line.slice(6).trim()
    else if (line.startsWith('data:')) data.push(line.slice(5).replace(/^ /, ''))
  }
  if (!data.length) return null
  return { event, data: data.join('\n') }
}

function streamError(message, status, code) {
  const err = new Error(message)
  err.status = status || 0
  err.code = code || ''
  return err
}

// readProvisioningEvents reads one SSE response until the body ends or the
// signal aborts. onReady runs once, on the ready frame. onJob runs for each
// job frame. A 401 ends the session the same way api.js does.
export async function readProvisioningEvents({ path, fetchImpl, signal, onJob, onReady }) {
  const doFetch = fetchImpl || fetch
  let res
  try {
    res = await doFetch(path, {
      credentials: 'include',
      headers: { Accept: 'text/event-stream' },
      signal,
    })
  } catch (err) {
    if (err?.name === 'AbortError') throw err
    throw streamError('网络连接失败，请检查网络后重试', 0, 'NETWORK_ERROR')
  }
  if (res.status === 401) {
    let code = ''
    try {
      const data = await res.json()
      code = typeof data?.code === 'string' ? data.code : ''
    } catch {
      // a 401 with no JSON still ends the session
    }
    if (typeof window !== 'undefined') {
      window.dispatchEvent(new CustomEvent('cp:unauthorized', { detail: code }))
    }
    throw streamError('unauthorized', 401, code)
  }
  if (!res.ok) {
    let data = {}
    try {
      data = await res.json()
    } catch {
      data = {}
    }
    const code = typeof data.code === 'string' ? data.code : ''
    const message = typeof data.error === 'string' ? data.error : '开通状态推送不可用'
    throw streamError(message, res.status, code)
  }
  if (!res.body || typeof res.body.getReader !== 'function') {
    throw streamError('开通状态推送不可用', 0, 'SSE_UNSUPPORTED')
  }
  const reader = res.body.getReader()
  const dec = new TextDecoder()
  let buf = ''
  let ready = false
  try {
    while (true) {
      const { value, done } = await reader.read()
      if (done) return
      buf += dec.decode(value, { stream: true })
      const taken = takeSSEEvents(buf)
      buf = taken.rest
      for (const ev of taken.events) {
        if (ev.event === 'ready' && !ready) {
          ready = true
          onReady?.()
        } else if (ev.event === 'job') {
          let payload
          try {
            payload = JSON.parse(ev.data)
          } catch {
            continue
          }
          try {
            onJob?.(payload)
          } catch {
            // the page handles its own refresh errors
          }
        } else if (ev.event === 'bye') {
          throw streamError('stream closed', 0, 'SSE_BYE')
        }
      }
    }
  } finally {
    try {
      reader.releaseLock()
    } catch {
      // already released
    }
  }
}

// watchProvisioningEvents keeps one stream open. onLive(true) means frames are
// flowing; onLive(false) means the page should poll. A 401, a 400, or
// SSE_DISABLED does not retry. Anything else retries after retryMs.
// path may be a function so a reconnect uses the newest cursor.
export function watchProvisioningEvents(options = {}) {
  const onJob = options.onJob
  const onLive = options.onLive
  const fetchImpl = options.fetchImpl
  const pathOf = typeof options.path === 'function' ? options.path : () => options.path || PROVISION_EVENTS_PATH
  const retryMs = options.retryMs ?? PROVISION_SSE_RETRY_MS
  let stopped = false
  let ctrl = null
  let timer = null
  let live = false

  function setLive(up) {
    if (live === up) return
    live = up
    onLive?.(up)
  }

  async function run() {
    if (stopped) return
    ctrl = new AbortController()
    try {
      await readProvisioningEvents({
        path: pathOf(),
        fetchImpl,
        signal: ctrl.signal,
        onJob,
        onReady() {
          setLive(true)
        },
      })
      if (stopped) return
      setLive(false)
    } catch (err) {
      if (stopped || err?.name === 'AbortError') return
      setLive(false)
      if (err?.status === 401 || err?.status === 400 || err?.code === 'SSE_DISABLED' || err?.code === 'SSE_UNSUPPORTED') return
    }
    if (stopped) return
    timer = setTimeout(run, retryMs)
  }

  run()
  return {
    close() {
      stopped = true
      if (timer !== null) {
        clearTimeout(timer)
        timer = null
      }
      ctrl?.abort()
      setLive(false)
    },
  }
}
