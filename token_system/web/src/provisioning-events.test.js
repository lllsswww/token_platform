import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises } from '@vue/test-utils'
import {
  latestUpdatedAt,
  provisioningEventsPath,
  readProvisioningEvents,
  takeSSEEvents,
  watchProvisioningEvents,
} from './provisioning-events'

afterEach(() => {
  vi.useRealTimers()
})

describe('frames', () => {
  it('keeps a partial frame and ignores comments', () => {
    const first = takeSSEEvents('event: ready\ndata: {}\n\n: ping\n\nevent: job\ndata: {"a":')
    expect(first.events).toEqual([{ event: 'ready', data: '{}' }])
    const second = takeSSEEvents(first.rest + '1}\n\n')
    expect(second.events).toEqual([{ event: 'job', data: '{"a":1}' }])
    expect(second.rest).toBe('')
  })

  it('uses the newest updated_at as since', () => {
    const path = provisioningEventsPath([
      { updated_at: '2026-11-18T01:00:00Z' },
      { updated_at: '2026-11-18T02:00:00+08:00' },
    ])
    expect(latestUpdatedAt([{ updated_at: 'not-a-time' }])).toBe('')
    // 02:00+08 is the previous evening in UTC, so the Z timestamp is newer
    // even though it sorts first as text.
    expect(decodeURIComponent(path)).toBe('/api/v1/provisioning/events?since=2026-11-18T01:00:00Z')
  })
})

function streamBody(chunks) {
  let i = 0
  return {
    getReader() {
      return {
        async read() {
          if (i >= chunks.length) return { value: undefined, done: true }
          return { value: new TextEncoder().encode(chunks[i++]), done: false }
        },
        releaseLock() {},
      }
    },
  }
}

describe('readProvisioningEvents', () => {
  it('reports ready once and each job', async () => {
    const jobs = []
    let ready = 0
    const fetchImpl = vi.fn(async () => ({
      ok: true,
      status: 200,
      body: streamBody([
        'event: ready\ndata: {}\n\n',
        'event: job\ndata: {"provisioning_id":"PRV1","status":"ACTIVE"}\n\n',
        'event: job\ndata: {bad}\n\n',
      ]),
    }))
    await readProvisioningEvents({
      path: '/api/v1/provisioning/events',
      fetchImpl,
      onReady() { ready += 1 },
      onJob(ev) { jobs.push(ev) },
    })
    expect(ready).toBe(1)
    expect(jobs).toEqual([{ provisioning_id: 'PRV1', status: 'ACTIVE' }])
    expect(fetchImpl.mock.calls[0][1].credentials).toBe('include')
  })

  it('ends the session on 401 and does not retry when the stream is disabled', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const ended = []
    const onEnd = (ev) => ended.push(ev.detail)
    window.addEventListener('cp:unauthorized', onEnd)
    const fetchImpl = vi.fn(async () => ({ ok: false, status: 401, json: async () => ({ code: 'ACCOUNT_DISABLED' }) }))
    const live = []
    const watch = watchProvisioningEvents({
      fetchImpl,
      onLive(up) { live.push(up) },
      retryMs: 8000,
    })
    await flushPromises()
    expect(ended).toEqual(['ACCOUNT_DISABLED'])
    await vi.advanceTimersByTimeAsync(60_000)
    expect(fetchImpl).toHaveBeenCalledTimes(1)
    expect(live).toEqual([])
    watch.close()
    window.removeEventListener('cp:unauthorized', onEnd)

    fetchImpl.mockResolvedValue({ ok: false, status: 404, json: async () => ({ error: 'closed', code: 'SSE_DISABLED' }) })
    const again = watchProvisioningEvents({ fetchImpl, onLive() {}, retryMs: 8000 })
    await flushPromises()
    expect(fetchImpl).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(fetchImpl).toHaveBeenCalledTimes(2)
    again.close()
  })

  it('retries after the body drops and stops when closed', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    const live = []
    const fetchImpl = vi.fn(async () => ({
      ok: true,
      status: 200,
      body: streamBody(['event: ready\ndata: {}\n\nevent: bye\ndata: {"reason":"error"}\n\n']),
    }))
    const watch = watchProvisioningEvents({
      fetchImpl,
      path: () => '/api/v1/provisioning/events?since=1',
      onLive(up) { live.push(up) },
      retryMs: 8000,
    })
    await flushPromises()
    expect(live).toEqual([true, false])
    await vi.advanceTimersByTimeAsync(8000)
    await flushPromises()
    expect(fetchImpl).toHaveBeenCalledTimes(2)
    watch.close()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(fetchImpl).toHaveBeenCalledTimes(2)
  })
})
