import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { request, setApiHooks } from './api'

function reply(status, body, headers = {}) {
  return new Response(body === undefined ? null : JSON.stringify(body), { status, headers })
}

let fetchMock
beforeEach(() => {
  fetchMock = vi.fn()
  vi.stubGlobal('fetch', fetchMock)
  setApiHooks(null)
})
afterEach(() => {
  vi.unstubAllGlobals()
})

async function failure(promise) {
  try {
    await promise
  } catch (e) {
    return e
  }
  throw new Error('expected the request to fail')
}

describe('request() error parsing', () => {
  it('puts status, code and request_id on the thrown Error', async () => {
    fetchMock.mockResolvedValue(reply(409, { error: '商品仍被引用', code: 'SKU_IN_USE', request_id: 'req-12345678' }))
    const e = await failure(request('/api/v1/skus/1', { method: 'DELETE' }))
    expect(e).toBeInstanceOf(Error)
    expect(e.message).toBe('商品仍被引用')
    expect(e.status).toBe(409)
    expect(e.code).toBe('SKU_IN_USE')
    expect(e.request_id).toBe('req-12345678')
  })

  it('falls back to the X-Request-Id header and to empty strings', async () => {
    fetchMock.mockResolvedValueOnce(reply(500, { error: '服务内部错误' }, { 'X-Request-Id': 'hdr-87654321' }))
    const a = await failure(request('/x'))
    expect(a.request_id).toBe('hdr-87654321')
    expect(a.code).toBe('')

    fetchMock.mockResolvedValueOnce(reply(400, { error: 'bad' }))
    const b = await failure(request('/x'))
    expect(b.request_id).toBe('')
  })

  it('still reads the old nested error shape', async () => {
    fetchMock.mockResolvedValue(reply(400, { error: { message: 'nested' } }))
    const e = await failure(request('/x'))
    expect(e.message).toBe('nested')
  })

  it('401 still announces the end of the session (unchanged)', async () => {
    const seen = []
    const on = (ev) => seen.push(ev.detail)
    window.addEventListener('cp:unauthorized', on)
    fetchMock.mockResolvedValue(reply(401, { error: 'unauthorized', code: 'SESSION_EXPIRED' }))
    await failure(request('/api/v1/tenants'))
    window.removeEventListener('cp:unauthorized', on)
    expect(seen).toEqual(['SESSION_EXPIRED'])
  })

  it('REAUTH_REQUIRED (403) does not log the user out', async () => {
    const on = vi.fn()
    window.addEventListener('cp:unauthorized', on)
    fetchMock.mockResolvedValue(reply(403, { error: '需要重新验证', code: 'REAUTH_REQUIRED' }))
    const e = await failure(request('/api/v1/bills/B1/adjust', { method: 'POST', body: '{}' }))
    window.removeEventListener('cp:unauthorized', on)
    expect(e.code).toBe('REAUTH_REQUIRED')
    expect(on).not.toHaveBeenCalled()
  })

  it('returns null for 204 and the body for success', async () => {
    fetchMock.mockResolvedValueOnce(new Response(null, { status: 204 }))
    expect(await request('/x')).toBeNull()
    fetchMock.mockResolvedValueOnce(reply(200, { ok: true }))
    expect(await request('/x')).toEqual({ ok: true })
  })
})

describe('request() step-up replay', () => {
  const need = () => reply(403, { error: '需要重新验证', code: 'REAUTH_REQUIRED', request_id: 'r1r1r1r1' })

  it('asks for the password once, then replays the original request', async () => {
    const reauth = vi.fn().mockResolvedValue(true)
    setApiHooks({ reauth })
    fetchMock.mockResolvedValueOnce(need()).mockResolvedValueOnce(reply(200, { done: 1 }))

    const out = await request('/api/v1/bills/B1/adjust', { method: 'POST', body: '{"amount":"1"}' })

    expect(out).toEqual({ done: 1 })
    expect(reauth).toHaveBeenCalledTimes(1)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    const [url1, init1] = fetchMock.mock.calls[0]
    const [url2, init2] = fetchMock.mock.calls[1]
    expect(url2).toBe(url1)
    expect(init2.method).toBe('POST')
    expect(init2.body).toBe(init1.body)
  })

  it('gives up with the original error when the dialog is cancelled', async () => {
    setApiHooks({ reauth: vi.fn().mockResolvedValue(false) })
    fetchMock.mockResolvedValueOnce(need())
    const e = await failure(request('/x', { method: 'POST', body: '{}' }))
    expect(e.code).toBe('REAUTH_REQUIRED')
    expect(e.cancelled).toBe(true)
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('does not loop when the server keeps asking', async () => {
    const reauth = vi.fn().mockResolvedValue(true)
    setApiHooks({ reauth })
    fetchMock.mockImplementation(async () => need()) // a fresh Response each time
    const e = await failure(request('/x', { method: 'POST', body: '{}' }))
    expect(e.code).toBe('REAUTH_REQUIRED')
    expect(reauth).toHaveBeenCalledTimes(1)
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  it('without hooks the error is thrown as before', async () => {
    fetchMock.mockResolvedValue(need())
    const e = await failure(request('/x', { method: 'POST', body: '{}' }))
    expect(e.code).toBe('REAUTH_REQUIRED')
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('REASON_REQUIRED: replays with an X-Audit-Reason header (percent-encoded)', async () => {
    const reason = vi.fn().mockResolvedValue('客户补差价 三号单')
    setApiHooks({ reason })
    fetchMock
      .mockResolvedValueOnce(reply(400, { error: '请填写操作原因（至少 4 个字）', code: 'REASON_REQUIRED' }))
      .mockResolvedValueOnce(reply(200, { ok: true }))

    const out = await request('/api/v1/credits', { method: 'POST', body: '{}', headers: { 'X-Foo': '1' } })

    expect(out).toEqual({ ok: true })
    expect(reason).toHaveBeenCalledWith('请填写操作原因（至少 4 个字）')
    const headers = fetchMock.mock.calls[1][1].headers
    expect(decodeURIComponent(headers['X-Audit-Reason'])).toBe('客户补差价 三号单')
    expect(headers['X-Foo']).toBe('1')
    expect(headers['Content-Type']).toBe('application/json')
  })

  it('password first, then reason, each asked once', async () => {
    const reauth = vi.fn().mockResolvedValue(true)
    const reason = vi.fn().mockResolvedValue('补差价说明')
    setApiHooks({ reauth, reason })
    fetchMock
      .mockResolvedValueOnce(need())
      .mockResolvedValueOnce(reply(400, { error: '请填写操作原因', code: 'REASON_REQUIRED' }))
      .mockResolvedValueOnce(reply(200, { ok: 1 }))
    expect(await request('/x', { method: 'POST', body: '{}' })).toEqual({ ok: 1 })
    expect(reauth).toHaveBeenCalledTimes(1)
    expect(reason).toHaveBeenCalledTimes(1)
    expect(fetchMock).toHaveBeenCalledTimes(3)
  })

  it('REASON_REQUIRED cancelled: error carries cancelled', async () => {
    setApiHooks({ reason: vi.fn().mockResolvedValue('') })
    fetchMock.mockResolvedValueOnce(reply(400, { error: '请填写操作原因', code: 'REASON_REQUIRED' }))
    const e = await failure(request('/x', { method: 'POST', body: '{}' }))
    expect(e.cancelled).toBe(true)
  })
})
