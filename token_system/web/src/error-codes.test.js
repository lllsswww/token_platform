import { describe, expect, it } from 'vitest'
import { describeError, errorCodeInfo, knownErrorCodes } from './error-codes'

describe('describeError', () => {
  it('uses the mapped Chinese text and hint for a known code', () => {
    const d = describeError({ code: 'INSUFFICIENT_RESOURCE_INVENTORY', message: 'no reachable inventory', request_id: 'abc12345' })
    expect(d.message).toBe('资源库存不足')
    expect(d.hint).not.toBe('')
    expect(d.requestId).toBe('abc12345')
  })

  it('keeps the server sentence where the map says so (REAUTH_REQUIRED, REASON_REQUIRED)', () => {
    expect(describeError({ code: 'REASON_REQUIRED', message: '请填写操作原因（至少 4 个字）' }).message).toBe('请填写操作原因（至少 4 个字）')
    expect(describeError({ code: 'REAUTH_REQUIRED', message: '此操作需要重新输入登录密码确认身份' }).hint).toContain('密码')
  })

  it('falls back to the raw message, then to the fallback text', () => {
    expect(describeError({ code: 'SOMETHING_NEW', message: 'boom' }).message).toBe('boom')
    expect(describeError({}, '保存失败').message).toBe('保存失败')
    expect(describeError(null).message).toBe('操作失败')
  })

  it('flags cancelled step-up requests', () => {
    expect(describeError({ code: 'REAUTH_REQUIRED', cancelled: true }).cancelled).toBe(true)
    expect(describeError({ code: 'X' }).cancelled).toBe(false)
  })

  it('does not treat object prototype keys as codes', () => {
    expect(errorCodeInfo('constructor')).toBeNull()
    expect(errorCodeInfo('')).toBeNull()
  })
})

describe('code table', () => {
  it('covers the step-up codes and the catalog MapError codes', () => {
    const codes = knownErrorCodes()
    for (const c of [
      'REAUTH_REQUIRED', 'REASON_REQUIRED', 'REAUTH_INVALID_PASSWORD',
      'BUNDLE_BINDING_VIOLATION', 'INSUFFICIENT_RESOURCE_INVENTORY', 'SKU_OFF_SHELF', 'DELIVERY_NOT_READY', 'SKU_PRICE_MISSING',
      'NOT_FOUND', 'ALREADY_RELEASED', 'INVALID_REQUEST', 'SKU_IN_USE', 'INTERNAL_ERROR',
    ]) {
      expect(codes).toContain(c)
    }
  })
})
