import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))
const route = reactive({ query: {} })
vi.mock('vue-router', () => ({ useRoute: () => route }))

import { applyIdentity, clearSession } from '../auth'
import Tenants from './Tenants.vue'

let w
beforeEach(() => {
  route.query = {}
  mocks.listTenants = vi.fn(async (p) => ({ items: [{ id: 1, name: `T-${p.q || 'all'}`, status: 'active' }], total: 1, page: 1, page_size: 20 }))
  applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['tenant.read'], data_scope: { type: 'platform' } })
})
afterEach(() => {
  w?.unmount()
  w = null
  clearSession()
})

async function open() {
  w = mount(Tenants, { attachTo: document.body, global: { stubs: { 'router-link': true } } })
  await flushPromises()
}

describe('/tenants?q= (opened from the quick search)', () => {
  it('without q the list is not searched', async () => {
    await open()
    expect(mocks.listTenants).toHaveBeenCalledTimes(1)
    expect(mocks.listTenants.mock.calls[0][0]).not.toHaveProperty('q')
  })

  it('opens already searched by name, in one request, with the text in the search box', async () => {
    route.query = { q: ' Acme ' }
    await open()
    expect(mocks.listTenants).toHaveBeenCalledTimes(1)
    expect(mocks.listTenants.mock.calls[0][0]).toMatchObject({ q: 'Acme', page: 1 })
    expect(w.find('input[type="search"], input[data-dt-search]').element.value).toBe('Acme')
  })

  it('a second quick search from the same page searches again', async () => {
    await open()
    route.query = { q: 'Beta' }
    await flushPromises()
    expect(mocks.listTenants).toHaveBeenCalledTimes(2)
    expect(mocks.listTenants.mock.calls[1][0]).toMatchObject({ q: 'Beta', page: 1 })
    route.query = {}
    await flushPromises()
    expect(mocks.listTenants).toHaveBeenCalledTimes(3)
    expect(mocks.listTenants.mock.calls[2][0]).not.toHaveProperty('q')
  })

  it('ignores a q that is not a string', async () => {
    route.query = { q: ['a', 'b'] }
    await open()
    expect(mocks.listTenants.mock.calls[0][0]).not.toHaveProperty('q')
  })
})
