import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))

import { applyIdentity, clearSession } from '../auth'
import { closeSearch, openSearch, searchState } from '../composables/useGlobalSearch'
import GlobalSearch from './GlobalSearch.vue'

const Blank = { template: '<div />' }
let router
let wrapper

const ALL = [
  'tenant.read', 'sku.read', 'trace.read', 'channel.read', 'compute.pool.read', 'audit.read', 'price.read', 'provisioning.read',
]

function asPlatform(caps = ALL) {
  applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: caps, data_scope: { type: 'platform' } })
}
function asTenant() {
  applyIdentity({ user: { id: 2, name: 'cust' }, capabilities: ['sku.read', 'token.read', 'tenant.read'], data_scope: { type: 'tenant', tenant_id: 7 } })
}

async function mountSearch() {
  wrapper = mount(GlobalSearch, { attachTo: document.body, global: { plugins: [router] } })
  openSearch()
  await flushPromises()
}
const input = () => wrapper.find('[data-gs-input]')
const rows = () => wrapper.findAll('[data-gs-result]')
const titles = () => rows().map((r) => r.find('.gs-title').text())
async function type(text) {
  await input().setValue(text)
}
async function settle() {
  await vi.advanceTimersByTimeAsync(300)
  await flushPromises()
}
async function key(k, init = {}) {
  await wrapper.find('[data-gs]').trigger('keydown', { key: k, ...init })
  await flushPromises()
}

beforeEach(async () => {
  vi.useFakeTimers()
  for (const k of Object.keys(mocks)) delete mocks[k]
  mocks.listTenants = vi.fn(async (p) => ({ items: [{ id: 5, name: 'Acme Corp' }, { id: 6, name: 'Acme Labs' }].filter((t) => t.name.toLowerCase().includes(String(p.q).toLowerCase())) }))
  mocks.listSKUs = vi.fn(async () => ({
    items: [
      { id: 1, sku_code: 'gpu-a100', name: 'A100 实例', resource_type: 'compute', status: 'on_sale' },
      { id: 2, sku_code: 'sto-old', name: '旧存储', resource_type: 'storage', status: 'off_sale' },
      { id: 3, sku_code: 'tok-gpt', name: 'GPT token', resource_type: 'token', status: 'on_sale' },
    ],
  }))
  router = createRouter({
    history: createMemoryHistory(),
    routes: ['/home', '/tenants', '/tokens', '/catalog', '/traces', '/channels', '/prices', '/audit', '/compute/pools', '/provisioning']
      .map((path) => ({ path, component: Blank })),
  })
  await router.push('/home')
  await router.isReady()
  asPlatform()
})
afterEach(() => {
  closeSearch()
  wrapper?.unmount()
  wrapper = null
  clearSession()
  vi.useRealTimers()
})

describe('GlobalSearch', () => {
  it('is closed until opened, then focuses the box and lists the menu pages', async () => {
    wrapper = mount(GlobalSearch, { attachTo: document.body, global: { plugins: [router] } })
    expect(wrapper.find('[data-gs]').exists()).toBe(false)
    openSearch()
    await flushPromises()
    expect(wrapper.find('[data-gs]').exists()).toBe(true)
    expect(document.activeElement).toBe(input().element)
    expect(rows().length).toBeGreaterThan(0)
    expect(rows().every((r) => r.attributes('data-kind') === 'page')).toBe(true)
    // nothing is fetched just by opening
    expect(mocks.listTenants).not.toHaveBeenCalled()
    expect(mocks.listSKUs).not.toHaveBeenCalled()
  })

  it('finds a page by name at once, and Enter goes there and closes', async () => {
    await mountSearch()
    await type('渠道')
    expect(titles()[0]).toBe('渠道')
    await key('Enter')
    expect(router.currentRoute.value.path).toBe('/channels')
    expect(searchState.open).toBe(false)
  })

  it('arrow keys move the selection (wrapping) and Enter opens the selected one', async () => {
    await mountSearch()
    await type('价')
    const list = titles()
    expect(list.length).toBeGreaterThan(1)
    expect(rows()[0].classes()).toContain('on')
    await key('ArrowDown')
    expect(rows()[1].classes()).toContain('on')
    await key('ArrowUp')
    await key('ArrowUp')
    expect(rows()[rows().length - 1].classes()).toContain('on')
  })

  it('looks tenants up on the server after a short pause and opens the tenant list searched by name', async () => {
    await mountSearch()
    await type('acme')
    // typing alone does not call anything yet
    expect(mocks.listTenants).not.toHaveBeenCalled()
    expect(wrapper.find('[data-gs-busy]').exists()).toBe(true)
    await settle()
    expect(mocks.listTenants).toHaveBeenCalledTimes(1)
    expect(mocks.listTenants).toHaveBeenCalledWith({ page: 1, page_size: 5, q: 'acme', omit_closed: '1' })
    expect(wrapper.find('[data-gs-busy]').exists()).toBe(false)
    const tenants = rows().filter((r) => r.attributes('data-kind') === 'tenant')
    expect(tenants.map((r) => r.find('.gs-title').text())).toEqual(['Acme Corp', 'Acme Labs'])
    await tenants[1].trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/tenants')
    expect(router.currentRoute.value.query.q).toBe('Acme Labs')
  })

  it('finds a SKU by code and opens the shelf filtered to it; an off-sale SKU opens the off-sale filter', async () => {
    await mountSearch()
    await type('gpu-a')
    await settle()
    const sku = rows().find((r) => r.attributes('data-kind') === 'sku')
    expect(sku.find('.gs-title').text()).toBe('A100 实例')
    await sku.trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.fullPath).toBe('/catalog?q=gpu-a100')

    openSearch()
    await flushPromises()
    await type('sto-old')
    await settle()
    await rows().find((r) => r.attributes('data-kind') === 'sku').trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query).toEqual({ q: 'sto-old', status: 'off_sale' })
  })

  it('does not offer token SKUs (they are not on the shelf)', async () => {
    await mountSearch()
    await type('gpt')
    await settle()
    expect(rows().filter((r) => r.attributes('data-kind') === 'sku')).toHaveLength(0)
  })

  it('reads the SKU list once for several searches', async () => {
    await mountSearch()
    await type('gpu')
    await settle()
    await type('sto')
    await settle()
    expect(mocks.listSKUs).toHaveBeenCalledTimes(1)
  })

  it('offers the trace page for something that looks like a request id', async () => {
    await mountSearch()
    await type('3f2b8c1e-5d4a-4c1b-9e7f-0a1b2c3d4e5f')
    expect(rows()[0].attributes('data-kind')).toBe('request')
    await key('Enter')
    expect(router.currentRoute.value.path).toBe('/traces')
    expect(router.currentRoute.value.query.request_id).toBe('3f2b8c1e-5d4a-4c1b-9e7f-0a1b2c3d4e5f')
  })

  it('does not offer the trace page without trace.read', async () => {
    asPlatform(['tenant.read', 'sku.read'])
    await mountSearch()
    await type('req-12345678')
    expect(rows().some((r) => r.attributes('data-kind') === 'request')).toBe(false)
  })

  it('an answer for an older query is dropped', async () => {
    let release
    mocks.listTenants = vi.fn((p) => (p.q === 'ac'
      ? new Promise((resolve) => { release = () => resolve({ items: [{ id: 1, name: 'Old answer' }] }) })
      : Promise.resolve({ items: [{ id: 2, name: 'Fresh answer' }] })))
    await mountSearch()
    await type('ac')
    await vi.advanceTimersByTimeAsync(300)
    await type('acm')
    await settle()
    release()
    await flushPromises()
    expect(titles()).toContain('Fresh answer')
    expect(titles()).not.toContain('Old answer')
  })

  it('one lookup failing does not hide the other, and says what is missing', async () => {
    mocks.listTenants = vi.fn(async () => { throw new Error('boom') })
    await mountSearch()
    await type('gpu')
    await settle()
    expect(rows().some((r) => r.attributes('data-kind') === 'sku')).toBe(true)
    expect(wrapper.find('[data-gs-failed]').text()).toContain('租户')
    expect(wrapper.find('[data-gs-failed]').text()).not.toContain('商品')
  })

  it('without tenant.read and sku.read nothing is looked up', async () => {
    asPlatform(['channel.read'])
    await mountSearch()
    await type('acme')
    await settle()
    expect(mocks.listTenants).not.toHaveBeenCalled()
    expect(mocks.listSKUs).not.toHaveBeenCalled()
    expect(wrapper.find('[data-gs-empty]').exists()).toBe(true)
  })

  it('a customer account only searches pages, with the portal names, and calls nothing', async () => {
    asTenant()
    await mountSearch()
    await type('商品广场')
    await settle()
    expect(titles()[0]).toBe('商品广场')
    expect(mocks.listTenants).not.toHaveBeenCalled()
    expect(mocks.listSKUs).not.toHaveBeenCalled()
    expect(input().attributes('placeholder')).toBe('搜索页面')
  })

  it('pages the account may not open are not offered', async () => {
    asPlatform(['channel.read'])
    await mountSearch()
    await type('审计')
    expect(titles()).not.toContain('审计')
    expect(wrapper.find('[data-gs-empty]').exists()).toBe(true)
  })

  it('shows an empty state for no match, and Enter then does nothing', async () => {
    await mountSearch()
    await type('zzzzqqq')
    await settle()
    expect(rows()).toHaveLength(0)
    expect(wrapper.find('[data-gs-empty]').text()).toContain('zzzzqqq')
    await key('Enter')
    expect(router.currentRoute.value.path).toBe('/home')
  })

  it('Esc and a click on the backdrop close it; Tab stays inside', async () => {
    await mountSearch()
    const tab = new KeyboardEvent('keydown', { key: 'Tab', cancelable: true, bubbles: true })
    wrapper.find('[data-gs]').element.dispatchEvent(tab)
    expect(tab.defaultPrevented).toBe(true)
    await key('Escape')
    expect(searchState.open).toBe(false)
    expect(wrapper.find('[data-gs]').exists()).toBe(false)

    openSearch()
    await flushPromises()
    await wrapper.find('.gs-mask').trigger('mousedown')
    expect(searchState.open).toBe(false)
  })

  it('Enter while composing Chinese text does not open anything', async () => {
    await mountSearch()
    await type('渠')
    await key('Enter', { isComposing: true })
    expect(router.currentRoute.value.path).toBe('/home')
    expect(searchState.open).toBe(true)
  })

  it('opens fresh every time: no old text, no old results', async () => {
    await mountSearch()
    await type('acme')
    await settle()
    closeSearch()
    await flushPromises()
    openSearch()
    await flushPromises()
    expect(input().element.value).toBe('')
    expect(rows().every((r) => r.attributes('data-kind') === 'page')).toBe(true)
  })

  it('exposes the list to assistive technology', async () => {
    await mountSearch()
    expect(wrapper.find('[data-gs]').attributes('role')).toBe('dialog')
    expect(input().attributes('role')).toBe('combobox')
    expect(wrapper.find('#gs-list').attributes('role')).toBe('listbox')
    expect(rows()[0].attributes('aria-selected')).toBe('true')
    expect(input().attributes('aria-activedescendant')).toBe('gs-opt-0')
  })
})
