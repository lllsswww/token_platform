import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { api } from './api'
import ReauthDialog from './components/ReauthDialog.vue'
import ConfirmDialog from './components/ConfirmDialog.vue'
import Toast from './components/Toast.vue'
import { cancelReauth, installReauthHooks } from './composables/useReauth'
import { ask } from './composables/useConfirm'
import { clearToasts, useToast } from './composables/useToast'

// Real api.js + real dialogs; only the network is faked.
function reply(status, body) {
  return new Response(JSON.stringify(body), { status })
}

let fetchMock
let wrapper
beforeEach(() => {
  fetchMock = vi.fn()
  vi.stubGlobal('fetch', fetchMock)
  installReauthHooks()
  clearToasts()
})
afterEach(() => {
  cancelReauth()
  wrapper?.unmount()
  vi.unstubAllGlobals()
})

describe('step-up flow with the real dialog', () => {
  it('REAUTH_REQUIRED -> password box -> /auth/reauth -> original request replayed', async () => {
    wrapper = mount(ReauthDialog, { attachTo: document.body })
    const calls = []
    fetchMock.mockImplementation(async (url, init) => {
      calls.push([url, init.method, init.body])
      if (url === '/api/v1/auth/reauth') return reply(200, { ok: true, ttl_sec: 300 })
      if (calls.filter((c) => c[0] === '/api/v1/bills/B1/adjust').length === 1) {
        return reply(403, { error: '此操作需要重新输入登录密码确认身份', code: 'REAUTH_REQUIRED' })
      }
      return reply(200, { adjusted: true })
    })

    const pending = api.adjustBill ? api.adjustBill('B1', { amount: '1' }) : Promise.reject(new Error('no adjustBill'))
    await flushPromises()

    expect(wrapper.find('input[type="password"]').exists()).toBe(true)
    await wrapper.find('input[type="password"]').setValue('good-password')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(await pending).toEqual({ adjusted: true })
    expect(calls.map((c) => c[0])).toEqual([
      '/api/v1/bills/B1/adjust',
      '/api/v1/auth/reauth',
      '/api/v1/bills/B1/adjust',
    ])
    expect(JSON.parse(calls[1][2])).toEqual({ password: 'good-password' })
    expect(calls[2][2]).toBe(calls[0][2])
    expect(wrapper.find('input').exists()).toBe(false) // dialog closed
  })

  it('wrong password shows the error and keeps the request waiting; cancel ends it', async () => {
    wrapper = mount(ReauthDialog, { attachTo: document.body })
    fetchMock.mockImplementation(async (url) => {
      if (url === '/api/v1/auth/reauth') return reply(403, { error: 'x', code: 'REAUTH_INVALID_PASSWORD' })
      return reply(403, { error: '需要验证', code: 'REAUTH_REQUIRED' })
    })
    const pending = api.adjustBill('B1', { amount: '1' }).catch((e) => e)
    await flushPromises()
    await wrapper.find('input[type="password"]').setValue('bad')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(wrapper.find('.alert.err').text()).toBe('密码不正确')
    await wrapper.find('button.secondary').trigger('click')
    const e = await pending
    expect(e.code).toBe('REAUTH_REQUIRED')
    expect(e.cancelled).toBe(true)
    expect(fetchMock.mock.calls.filter((c) => c[0] === '/api/v1/bills/B1/adjust')).toHaveLength(1)
  })

  it('REASON_REQUIRED -> reason box -> request replayed with the header', async () => {
    wrapper = mount(ReauthDialog, { attachTo: document.body })
    let n = 0
    fetchMock.mockImplementation(async (url, init) => {
      n += 1
      if (n === 1) return reply(400, { error: '请填写操作原因（至少 4 个字）', code: 'REASON_REQUIRED' })
      expect(decodeURIComponent(init.headers['X-Audit-Reason'])).toBe('客户补差价')
      return reply(200, { ok: true })
    })
    const pending = api.adjustBill('B1', { amount: '1' })
    await flushPromises()
    expect(wrapper.text()).toContain('请填写操作原因（至少 4 个字）')
    await wrapper.find('input').setValue('客户补差价')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(await pending).toEqual({ ok: true })
  })
})

describe('ConfirmDialog', () => {
  it('danger level: the confirm button stays disabled until the exact text is typed', async () => {
    wrapper = mount(ConfirmDialog, { attachTo: document.body })
    const result = ask({ level: 'danger', title: '删除商品', message: '删除？', expect: 'SKU-9', impact: ['影响 1'] })
    await flushPromises()
    const confirmBtn = () => wrapper.findAll('.dlg-actions button')[1]
    expect(wrapper.text()).toContain('影响 1')
    expect(confirmBtn().attributes('disabled')).toBeDefined()
    await wrapper.find('#dlg-typed').setValue('SKU-')
    expect(confirmBtn().attributes('disabled')).toBeDefined()
    await wrapper.find('#dlg-typed').setValue('SKU-9')
    expect(confirmBtn().attributes('disabled')).toBeUndefined()
    await confirmBtn().trigger('click')
    expect(await result).toBe(true)
  })

  it('cancel resolves false', async () => {
    wrapper = mount(ConfirmDialog, { attachTo: document.body })
    const result = ask({ level: 'caution', message: '释放？', impact: ['卡退回计算池'] })
    await flushPromises()
    await wrapper.findAll('.dlg-actions button')[0].trigger('click')
    expect(await result).toBe(false)
  })
})

describe('Toast', () => {
  it('shows the message and a copy button with the request id', async () => {
    const writeText = vi.fn().mockResolvedValue()
    vi.stubGlobal('navigator', { clipboard: { writeText } })
    wrapper = mount(Toast, { attachTo: document.body })
    useToast().error({ code: 'SKU_IN_USE', message: 'in use', request_id: 'req-zzzz9999' })
    await flushPromises()
    expect(wrapper.text()).toContain('商品仍被订单或资源引用')
    const copy = wrapper.find('.toast-copy')
    expect(copy.text()).toContain('req-zzzz9999')
    await copy.trigger('click')
    await flushPromises()
    expect(writeText).toHaveBeenCalledWith('req-zzzz9999')
    expect(wrapper.find('.toast-copy').text()).toBe('已复制')
  })
})
