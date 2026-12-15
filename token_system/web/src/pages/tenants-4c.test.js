import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))
const route = reactive({ query: {} })
vi.mock('vue-router', () => ({
  useRoute: () => route,
  useRouter: () => ({ push() {} }),
  onBeforeRouteLeave() {},
}))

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
    expect(mocks.listTenants.mock.calls[0][0]).toMatchObject({ omit_closed: '1', page: 1 })
    expect(mocks.listTenants.mock.calls[0][0]).not.toHaveProperty('q')
  })

  it('opens already searched by name, in one request, with the text in the search box', async () => {
    route.query = { q: ' Acme ' }
    await open()
    expect(mocks.listTenants).toHaveBeenCalledTimes(1)
    expect(mocks.listTenants.mock.calls[0][0]).toMatchObject({ q: 'Acme', page: 1, omit_closed: '1' })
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
    expect(mocks.listTenants.mock.calls[2][0]).toMatchObject({ omit_closed: '1' })
    expect(mocks.listTenants.mock.calls[2][0]).not.toHaveProperty('q')
  })

  it('shows a shell tenant as not yet a customer', async () => {
    mocks.listTenants = vi.fn(async () => ({
      items: [{ id: 3, name: '空壳', status: 'active', kind: 'enterprise', kyc_status: 'none', login_ready: false, opened: false }],
      total: 1, page: 1, page_size: 20,
    }))
    await open()
    expect(w.text()).toContain('未开通登录')
    await w.find('.tn-name').trigger('click')
    const detail = document.body.querySelector('[aria-label="客户详情"]')
    expect(detail).toBeTruthy()
    expect(detail.textContent).toContain('不会直接成为企业')
    expect(document.body.querySelector('.drawer')).toBeNull()
  })

  it('shows this tenant balance when the session can read accounts', async () => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['tenant.read', 'account.read'], data_scope: { type: 'platform' } })
    mocks.listAccounts = vi.fn(async () => ({
      items: [{ tenant_id: 1, spendable: '12.5000', available_credit: '20.0000', frozen_credit: '7.5000', currency: 'CNY' }],
    }))
    await open()
    await w.find('.tn-name').trigger('click')
    await flushPromises()
    expect(mocks.listAccounts).toHaveBeenCalledWith('tenant_id=1')
    const detail = document.body.querySelector('[aria-label="客户详情"]')
    expect(detail.textContent).toContain('可用余额')
    expect(detail.textContent).toContain('12.5000')
    expect(detail.textContent).toContain('账户余额')
    expect(detail.textContent).toContain('20.0000')
    expect(detail.textContent).toContain('冻结')
    expect(detail.textContent).toContain('7.5000')
    expect(detail.textContent).toContain('CNY')
  })

  it('says the tenant has no billing account', async () => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['tenant.read', 'account.read'], data_scope: { type: 'platform' } })
    mocks.listAccounts = vi.fn(async () => ({ items: [] }))
    await open()
    await w.find('.tn-name').trigger('click')
    await flushPromises()
    const detail = document.body.querySelector('[aria-label="客户详情"]')
    expect(detail.textContent).toContain('还没有计费账户')
    expect(detail.textContent).not.toContain('可用余额')
  })

  it('does not request accounts without account.read', async () => {
    mocks.listAccounts = vi.fn(async () => ({ items: [] }))
    await open()
    await w.find('.tn-name').trigger('click')
    await flushPromises()
    expect(mocks.listAccounts).not.toHaveBeenCalled()
    const detail = document.body.querySelector('[aria-label="客户详情"]')
    expect(detail.textContent).not.toContain('可用余额')
    expect(detail.textContent).not.toContain('还没有计费账户')
  })

  it('puts 删除 after 停用 when the operator can write', async () => {
    applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['tenant.read', 'tenant.write'], data_scope: { type: 'platform' } })
    mocks.listTenants = vi.fn(async () => ({
      items: [{ id: 1, name: 'Acme', status: 'active', kind: 'enterprise', kyc_status: 'verified', login_ready: true, account_ready: true, opened: true, billing_mode: 'prepaid' }],
      total: 1, page: 1, page_size: 20,
    }))
    await open()
    const labels = w.findAll('button').map((b) => b.text())
    const stop = labels.indexOf('停用')
    expect(stop).toBeGreaterThan(-1)
    expect(labels[stop + 1]).toBe('删除')
  })

  it('ignores a q that is not a string', async () => {
    route.query = { q: ['a', 'b'] }
    await open()
    expect(mocks.listTenants.mock.calls[0][0]).not.toHaveProperty('q')
  })
})
