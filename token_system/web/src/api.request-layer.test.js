import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { abortRouteRequests, request, READ_TIMEOUT_MS, WRITE_TIMEOUT_MS } from './api'
import { describeError } from './error-codes'

let fetchMock

function reply(status, body) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

// a request that never answers but honours the abort signal, like real fetch
function hang(_url, init) {
  return new Promise((_resolve, reject) => {
    init.signal.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')))
  })
}

beforeEach(() => {
  vi.useFakeTimers()
  fetchMock = vi.fn()
  vi.stubGlobal('fetch', fetchMock)
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

async function settle(promise) {
  return promise.then((value) => ({ value }), (error) => ({ error }))
}

describe('timeout', () => {
  it('a read times out after 15 s, is tried once more, then fails with REQUEST_TIMEOUT', async () => {
    expect(READ_TIMEOUT_MS).toBe(15000)
    fetchMock.mockImplementation(hang)
    const done = settle(request('/api/v1/health'))
    await vi.advanceTimersByTimeAsync(READ_TIMEOUT_MS - 1)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    await vi.advanceTimersByTimeAsync(300) // retry pause
    expect(fetchMock).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(READ_TIMEOUT_MS)
    const { error } = await done
    expect(error.code).toBe('REQUEST_TIMEOUT')
    expect(error.timeout).toBe(true)
    expect(error.status).toBe(0)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('a write gets 60 s, is never repeated, and says the action may have happened', async () => {
    expect(WRITE_TIMEOUT_MS).toBe(60000)
    fetchMock.mockImplementation(hang)
    const done = settle(request('/api/v1/orders', { method: 'POST', body: '{}' }))
    await vi.advanceTimersByTimeAsync(READ_TIMEOUT_MS + 1000)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(WRITE_TIMEOUT_MS)
    const { error } = await done
    expect(error.code).toBe('REQUEST_TIMEOUT')
    expect(error.message).toContain('可能已经生效')
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('timeout can be overridden per call; 0 means no limit', async () => {
    fetchMock.mockImplementation(hang)
    const quick = settle(request('/api/v1/x', { timeout: 100, noRetry: true }))
    await vi.advanceTimersByTimeAsync(100)
    expect((await quick).error.code).toBe('REQUEST_TIMEOUT')

    let release
    fetchMock.mockImplementation(() => new Promise((resolve) => { release = () => resolve(reply(200, { ok: 1 })) }))
    const slow = settle(request('/api/v1/y', { timeout: 0 }))
    await vi.advanceTimersByTimeAsync(10 * 60 * 1000)
    release()
    expect((await slow).value).toEqual({ ok: 1 })
  })

  it('no timer is left behind after a normal answer', async () => {
    fetchMock.mockResolvedValue(reply(200, { ok: true }))
    await request('/api/v1/health')
    expect(vi.getTimerCount()).toBe(0)
  })
})

describe('retry of idempotent reads', () => {
  it('retries a GET once after a network error', async () => {
    fetchMock.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValueOnce(reply(200, { ok: true }))
    const done = request('/api/v1/health')
    await vi.advanceTimersByTimeAsync(300)
    expect(await done).toEqual({ ok: true })
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('reports NETWORK_ERROR when the retry fails too (two calls, not more)', async () => {
    fetchMock.mockRejectedValue(new TypeError('Failed to fetch'))
    const done = settle(request('/api/v1/health'))
    await vi.advanceTimersByTimeAsync(300)
    const { error } = await done
    expect(error.code).toBe('NETWORK_ERROR')
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('retries a GET once after 502/503/504', async () => {
    for (const status of [502, 503, 504]) {
      fetchMock.mockReset()
      fetchMock.mockResolvedValueOnce(reply(status, { error: 'x' })).mockResolvedValueOnce(reply(200, { ok: status }))
      const done = request('/api/v1/health')
      await vi.advanceTimersByTimeAsync(300)
      expect(await done).toEqual({ ok: status })
      expect(fetchMock).toHaveBeenCalledTimes(2)
    }
  })

  it('does not retry answers that are real answers: 500, 404, 409', async () => {
    for (const status of [500, 404, 409]) {
      fetchMock.mockReset()
      fetchMock.mockResolvedValue(reply(status, { error: 'no', code: 'X' }))
      const { error } = await settle(request('/api/v1/thing'))
      expect(error.status).toBe(status)
      expect(fetchMock).toHaveBeenCalledTimes(1)
    }
  })

  it('never retries a write, whatever happens', async () => {
    fetchMock.mockResolvedValue(reply(503, { error: 'down' }))
    expect((await settle(request('/api/v1/orders', { method: 'POST', body: '{}' }))).error.status).toBe(503)
    expect(fetchMock).toHaveBeenCalledTimes(1)

    fetchMock.mockReset()
    fetchMock.mockRejectedValue(new TypeError('Failed to fetch'))
    expect((await settle(request('/api/v1/orders/1', { method: 'DELETE' }))).error.code).toBe('NETWORK_ERROR')
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('noRetry switches the retry off for a GET', async () => {
    fetchMock.mockResolvedValue(reply(503, { error: 'down' }))
    await settle(request('/api/v1/health', { noRetry: true }))
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })
})

describe('route cancellation', () => {
  it('abortRouteRequests cancels pending GETs without a retry', async () => {
    fetchMock.mockImplementation(hang)
    const a = settle(request('/api/v1/a'))
    const b = settle(request('/api/v1/b'))
    abortRouteRequests()
    const [ra, rb] = await Promise.all([a, b])
    for (const { error } of [ra, rb]) {
      expect(error.code).toBe('REQUEST_ABORTED')
      expect(error.aborted).toBe(true)
      expect(error.cancelled).toBe(true)
    }
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(describeError(ra.error).cancelled).toBe(true)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('does not cancel writes, nor reads marked persist', async () => {
    let answerWrite
    let answerRead
    fetchMock.mockImplementation((url) => new Promise((resolve) => {
      if (url === '/api/v1/orders') answerWrite = () => resolve(reply(200, { order: 1 }))
      else answerRead = () => resolve(reply(200, { n: 2 }))
    }))
    const write = settle(request('/api/v1/orders', { method: 'POST', body: '{}' }))
    const read = settle(request('/api/v1/notifications', { persist: true }))
    abortRouteRequests()
    answerWrite()
    answerRead()
    expect((await write).value).toEqual({ order: 1 })
    expect((await read).value).toEqual({ n: 2 })
  })

  it('a finished request is forgotten: aborting later does nothing', async () => {
    fetchMock.mockResolvedValue(reply(200, { ok: true }))
    await request('/api/v1/health')
    expect(() => abortRouteRequests()).not.toThrow()
  })

  it('an AbortSignal given by the caller cancels too', async () => {
    fetchMock.mockImplementation(hang)
    const ctrl = new AbortController()
    const done = settle(request('/api/v1/slow', { signal: ctrl.signal }))
    ctrl.abort()
    expect((await done).error.code).toBe('REQUEST_ABORTED')
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })
})
