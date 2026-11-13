import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))

import { applyIdentity, clearSession } from '../auth'
import Toast from '../components/Toast.vue'
import { clearToasts, toasts } from '../composables/useToast'
import { FormError, isInputProblem } from '../form-error'
import Safety from './Safety.vue'

let wrapper
beforeEach(() => {
  clearToasts()
  for (const k of Object.keys(mocks)) delete mocks[k]
  applyIdentity({ user: { id: 1 }, capabilities: ['safety.write'], data_scope: { type: 'platform' } })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  clearSession()
})

describe('form-error', () => {
  it('FormError and JSON SyntaxError are input problems; request errors are not', () => {
    expect(isInputProblem(new FormError('x'))).toBe(true)
    expect(isInputProblem(new SyntaxError('Unexpected token'))).toBe(true)
    expect(isInputProblem(Object.assign(new Error('boom'), { code: 'INTERNAL_ERROR' }))).toBe(false)
    expect(new FormError('请填写').message).toBe('请填写')
  })
})

describe('Safety keeps its validation messages inline', () => {
  async function openWords() {
    mocks.listSafetyWordlists = vi.fn(async () => ({ items: [{ id: 1, name: '敏感词', status: 'enabled' }] }))
    mocks.listSafetyRules = vi.fn(async () => ({ items: [] }))
    mocks.listSafetyWords = vi.fn(async () => ({ items: [] }))
    mocks.addSafetyWords = vi.fn(async () => ({ added: 1 }))
    wrapper = mount(defineComponent({ render: () => h('div', [h(Safety), h(Toast)]) }), {
      attachTo: document.body,
      global: { stubs: { 'router-link': true } },
    })
    await flushPromises()
    await wrapper.findAll('button').find((b) => b.text().trim() === '词条').trigger('click')
    await flushPromises()
  }

  it('an empty word list shows an inline banner, sends nothing, and shows no toast', async () => {
    await openWords()
    await wrapper.find('textarea').setValue('# 只有注释\n')
    await wrapper.find('form.drop-zone').trigger('submit')
    await flushPromises()
    expect(wrapper.find('.alert.err').text()).toContain('没有可导入的词条')
    expect(mocks.addSafetyWords).toHaveBeenCalledTimes(0)
    expect(toasts).toHaveLength(0)
  })

  it('the banner clears on the next successful submit', async () => {
    await openWords()
    await wrapper.find('textarea').setValue('# 只有注释')
    await wrapper.find('form.drop-zone').trigger('submit')
    await flushPromises()
    expect(wrapper.find('.alert.err').exists()).toBe(true)
    await wrapper.find('textarea').setValue('词A\n词B')
    await wrapper.find('form.drop-zone').trigger('submit')
    await flushPromises()
    expect(mocks.addSafetyWords).toHaveBeenCalledTimes(1)
    expect(wrapper.find('.alert.err').exists()).toBe(false)
    expect(toasts.map((t) => t.kind)).toEqual(['success'])
  })

  it('a failed request is still a toast, not a banner', async () => {
    await openWords()
    mocks.addSafetyWords = vi.fn(async () => { throw Object.assign(new Error('boom'), { code: 'INTERNAL_ERROR', request_id: 'req-12345678' }) })
    await wrapper.find('textarea').setValue('词A')
    await wrapper.find('form.drop-zone').trigger('submit')
    await flushPromises()
    expect(toasts[0]).toMatchObject({ kind: 'error', requestId: 'req-12345678' })
    expect(wrapper.find('.alert.err').exists()).toBe(false)
  })
})
