import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('../api', () => ({
  api: { reauth: vi.fn() },
  setApiHooks: vi.fn(),
}))

import { api, setApiHooks } from '../api'
import { ask, confirmState, normalizeConfirm, settleConfirm, typedMatches } from './useConfirm'
import {
  askPassword, askReason, cancelReauth, installReauthHooks, reauthState, submitReason, submitReauth,
} from './useReauth'
import { clearToasts, toasts, useToast } from './useToast'

describe('useConfirm', () => {
  it('normal: resolves true on confirm, false on cancel', async () => {
    const p = ask('确定吗')
    expect(confirmState.open).toBe(true)
    expect(confirmState.level).toBe('normal')
    settleConfirm(true)
    expect(await p).toBe(true)
    expect(confirmState.open).toBe(false)

    const q = ask({ message: 'x' })
    settleConfirm(false)
    expect(await q).toBe(false)
  })

  it('impact lines lift a normal confirm to caution', () => {
    expect(normalizeConfirm({ message: 'x', impact: ['会释放 3 个实例'] }).level).toBe('caution')
    expect(normalizeConfirm({ message: 'x', impact: [] }).level).toBe('normal')
  })

  it('danger needs the typed text; without `expect` it degrades to caution', () => {
    const d = normalizeConfirm({ level: 'danger', expect: ' SKU-1 ' })
    expect(d.level).toBe('danger')
    expect(d.expect).toBe('SKU-1')
    expect(typedMatches(d.expect, 'SKU-1')).toBe(true)
    expect(typedMatches(d.expect, ' SKU-1 ')).toBe(true)
    expect(typedMatches(d.expect, 'sku-1')).toBe(false)
    expect(typedMatches(d.expect, '')).toBe(false)
    expect(typedMatches('', '')).toBe(false)
    expect(normalizeConfirm({ level: 'danger' }).level).toBe('caution')
  })

  it('a second ask cancels the first', async () => {
    const first = ask('a')
    const second = ask('b')
    expect(await first).toBe(false)
    settleConfirm(true)
    expect(await second).toBe(true)
  })
})

describe('useToast', () => {
  beforeEach(() => clearToasts())
  afterEach(() => vi.useRealTimers())

  it('error() keeps the request id and the hint for copying', () => {
    useToast().error({ code: 'SKU_IN_USE', message: 'in use', request_id: 'req-aaaa1111' })
    expect(toasts).toHaveLength(1)
    expect(toasts[0]).toMatchObject({ kind: 'error', message: '商品仍被订单或资源引用', requestId: 'req-aaaa1111' })
    expect(toasts[0].hint).not.toBe('')
  })

  it('does not toast a cancelled step-up request', () => {
    expect(useToast().error({ code: 'REAUTH_REQUIRED', message: 'x', cancelled: true })).toBe(0)
    expect(toasts).toHaveLength(0)
  })

  it('success fades out, errors stay until closed', () => {
    vi.useFakeTimers()
    const t = useToast()
    t.success('已保存')
    t.error('出错了')
    expect(toasts).toHaveLength(2)
    vi.advanceTimersByTime(10000)
    expect(toasts.map((x) => x.kind)).toEqual(['error'])
    t.dismiss(toasts[0].id)
    expect(toasts).toHaveLength(0)
  })
})

describe('useReauth', () => {
  beforeEach(() => vi.clearAllMocks())
  afterEach(() => cancelReauth())

  it('registers itself as the api hooks', () => {
    installReauthHooks()
    expect(setApiHooks).toHaveBeenCalledWith({ reauth: askPassword, reason: askReason })
  })

  it('correct password: calls /auth/reauth and resolves true', async () => {
    api.reauth.mockResolvedValue({ ok: true })
    const p = askPassword()
    expect(reauthState.open).toBe(true)
    expect(reauthState.mode).toBe('password')
    await submitReauth('s3cret')
    expect(api.reauth).toHaveBeenCalledWith('s3cret')
    expect(await p).toBe(true)
    expect(reauthState.open).toBe(false)
  })

  it('wrong password: stays open with the reason shown, then cancel resolves false', async () => {
    api.reauth.mockRejectedValue(Object.assign(new Error('密码不正确'), { code: 'REAUTH_INVALID_PASSWORD' }))
    const p = askPassword()
    await submitReauth('nope')
    expect(reauthState.open).toBe(true)
    expect(reauthState.error).toBe('密码不正确')
    expect(reauthState.busy).toBe(false)
    cancelReauth()
    expect(await p).toBe(false)
  })

  it('empty password is rejected locally', async () => {
    askPassword()
    await submitReauth('')
    expect(api.reauth).not.toHaveBeenCalled()
    expect(reauthState.error).toBe('请输入密码')
  })

  it('several failed requests share one dialog', async () => {
    api.reauth.mockResolvedValue({ ok: true })
    const a = askPassword()
    const b = askPassword()
    await submitReauth('pw')
    expect(await a).toBe(true)
    expect(await b).toBe(true)
    expect(api.reauth).toHaveBeenCalledTimes(1)
  })

  it('reason: needs at least four characters, cancel resolves an empty string', async () => {
    const p = askReason('请填写操作原因')
    expect(reauthState.mode).toBe('reason')
    expect(reauthState.hint).toBe('请填写操作原因')
    submitReason('太短')
    expect(reauthState.open).toBe(true)
    expect(reauthState.error).not.toBe('')
    submitReason('  客户补差价  ')
    expect(await p).toBe('客户补差价')

    const q = askReason('')
    cancelReauth()
    expect(await q).toBe('')
  })
})
