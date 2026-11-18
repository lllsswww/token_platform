import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))

import { applyIdentity, clearSession } from '../auth'
import TenantSelect from './TenantSelect.vue'

const bulk = Array.from({ length: 30 }, (_, i) => ({ id: i + 1, name: `bulk-${i + 1}`, status: 'active' }))

let wrapper
beforeEach(() => {
  for (const k of Object.keys(mocks)) delete mocks[k]
  applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['tenant.read'], data_scope: { type: 'platform' } })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  vi.useRealTimers()
  clearSession()
})

function typeInto(input, value) {
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
}

async function open(props) {
  wrapper = mount(TenantSelect, { props, attachTo: document.body })
  await flushPromises()
  await wrapper.find('.search-select-trigger').trigger('click')
  await flushPromises()
  return document.querySelector('.search-select-query')
}

describe('TenantSelect searches the tenant list', () => {
  it('sends q after a keyword and does not paint the whole list when the box is cleared', async () => {
    vi.useFakeTimers()
    mocks.listTenants = vi.fn(async () => ({
      items: [{ id: 9, name: 'Acme', status: 'active' }, { id: 10, name: 'Beta', status: 'active' }],
      total: 2,
    }))
    const input = await open({ tenants: bulk })
    expect(document.body.textContent).not.toContain('bulk-30')
    expect(document.body.textContent).toContain('输入名称或编号查找')
    expect(mocks.listTenants).not.toHaveBeenCalled()

    typeInto(input, 'ac')
    await vi.advanceTimersByTimeAsync(250)
    await flushPromises()
    expect(mocks.listTenants).toHaveBeenCalledTimes(1)
    expect(mocks.listTenants).toHaveBeenCalledWith({ page: 1, page_size: 20, q: 'ac' })
    expect(document.body.textContent).toContain('Acme')
    expect(document.body.textContent).not.toContain('bulk-30')

    typeInto(input, '')
    await flushPromises()
    expect(mocks.listTenants).toHaveBeenCalledTimes(1)
    expect(document.body.textContent).not.toContain('Acme')
    expect(document.body.textContent).not.toContain('bulk-1')
    expect(document.body.textContent).toContain('输入名称或编号查找')
  })

  it('ignores a slow answer that belongs to an older keyword', async () => {
    vi.useFakeTimers()
    let release
    mocks.listTenants = vi.fn((p) => {
      if (p.q === 'a') return new Promise((r) => { release = r })
      return Promise.resolve({ items: [{ id: 2, name: 'Beta', status: 'active' }], total: 1 })
    })
    const input = await open({})
    typeInto(input, 'a')
    await vi.advanceTimersByTimeAsync(250)
    typeInto(input, 'be')
    await vi.advanceTimersByTimeAsync(250)
    await flushPromises()
    release({ items: [{ id: 1, name: 'Acme', status: 'active' }], total: 1 })
    await flushPromises()
    expect(document.body.textContent).toContain('Beta')
    expect(document.body.textContent).not.toContain('Acme')
  })

  it('resolves a preset id with q and does not request when the parent already has that row', async () => {
    mocks.listTenants = vi.fn(async () => ({
      items: [{ id: 9, name: 'Acme', status: 'active' }, { id: 90, name: 'ninety', status: 'active' }],
      total: 2,
    }))
    wrapper = mount(TenantSelect, { props: { modelValue: 9 }, attachTo: document.body })
    await flushPromises()
    expect(mocks.listTenants).toHaveBeenCalledWith({ page: 1, page_size: 20, q: '9' })
    expect(wrapper.text()).toContain('Acme')

    wrapper.unmount()
    mocks.listTenants.mockClear()
    wrapper = mount(TenantSelect, {
      props: { modelValue: 9, tenants: [{ id: 9, name: 'FromParent', status: 'active' }] },
      attachTo: document.body,
    })
    await flushPromises()
    expect(mocks.listTenants).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('FromParent')
  })
})
