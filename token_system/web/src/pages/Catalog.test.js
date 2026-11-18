import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const calls = []
const mocks = {}
function rec(name, ret) {
  return vi.fn(async (...args) => {
    calls.push([name, JSON.parse(JSON.stringify(args))])
    return typeof ret === 'function' ? ret(...args) : ret
  })
}

vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))
vi.mock('../composables/useConfirm', () => ({
  useConfirm: () => ({ ask: async () => true }),
}))

import { applyIdentity, clearSession } from '../auth'
import Catalog from './Catalog.vue'
import ConsoleCatalog from './ConsoleCatalog.vue'
import PortalShop from './PortalShop.vue'

const sku = (o) => ({
  id: 1, sku_code: 'x', name: 'X', resource_type: 'compute', billing_mode: 'metered', bill_unit: 'gpu_second',
  delivery_mode: 'provisioned', status: 'on_sale', audience: 'all', delivery_ready: true, deletable: true,
  spec: {}, price: { has_published: true, unit_price: '2', currency: 'CNY' }, bind_hints: [], refs: {}, ...o,
})
const items = [
  sku({ id: 1, sku_code: 'gpu-1', name: 'GPU One', spec: { pool_id: 1, gpu_count: 2, gpu_type: 'A100', model: 'm1', public_model: 'm1' } }),
  sku({ id: 2, sku_code: 'sto-1', name: 'Disk', resource_type: 'storage', billing_mode: 'subscription', spec: { capacity_gb: 100, stock: 5 } }),
  sku({ id: 3, sku_code: 'net-1', name: 'Net', resource_type: 'network', billing_mode: 'subscription', spec: { bandwidth_mbps: 1000, stock: 9 } }),
  sku({ id: 4, sku_code: 'sto-off', name: 'Old disk', resource_type: 'storage', billing_mode: 'subscription', status: 'off_sale', spec: { capacity_gb: 10, stock: 1 } }),
  sku({ id: 5, sku_code: 'net-nd', name: 'Sim net', resource_type: 'network', billing_mode: 'subscription', delivery_ready: false, spec: { bandwidth_mbps: 10, stock: 1 } }),
]
const bundles = [{
  id: 10, name: 'Workstation', status: 'on_sale', scenario_code: 'inference', scenario_name: '推理', duration_months: 3,
  items: [
    { sku_id: 1, sku_code: 'gpu-1', sku_name: 'GPU One', resource_type: 'compute', quantity: '1' },
    { sku_id: 2, sku_code: 'sto-1', sku_name: 'Disk', resource_type: 'storage', quantity: '1' },
    { sku_id: 3, sku_code: 'net-1', sku_name: 'Net', resource_type: 'network', quantity: '1' },
  ],
}]
const scenarios = [{ code: 'inference', name: '推理', summary: '', required_types: [], status: 'active' }]

let router
beforeEach(async () => {
  Element.prototype.scrollIntoView = function () {}
  mocks.listSKUs = rec('listSKUs', () => ({ items: JSON.parse(JSON.stringify(items)) }))
  mocks.listBundles = rec('listBundles', () => ({ items: JSON.parse(JSON.stringify(bundles)) }))
  mocks.listBundleScenarios = rec('listBundleScenarios', () => ({ items: scenarios }))
  mocks.catalogTargets = rec('catalogTargets', () => ({ models: ['m1'], pools: [{ id: 1, name: 'Pool A', gpu_type: 'A100', available: 4, capacity: 8 }] }))
  mocks.listTenants = rec('listTenants', () => ({ items: [{ id: 5, name: 'T5' }, { id: 6, name: 'T6' }] }))
  mocks.previewPlan = rec('previewPlan', () => ({ items: [{ sku_code: 'sto-1', name: 'Disk', resource_type: 'storage', billing_mode: 'subscription', quantity: '1', amount: 1 }] }))
  mocks.createOrder = rec('createOrder', () => ({ order_no: 'O-1' }))
  mocks.createSKU = rec('createSKU', () => ({}))
  router = createRouter({
    history: createMemoryHistory(),
    routes: ['/catalog', '/orders', '/routes', '/compute/pools'].map((path) => ({ path, component: { template: '<div />' } })),
  })
  await router.push('/catalog')
  await router.isReady()
})
afterEach(() => {
  clearSession()
  calls.length = 0
})

function asConsole() {
  applyIdentity({ user: { id: 1 }, capabilities: ['sku.read', 'sku.write', 'bundle.write', 'order.write', 'tenant.read'], data_scope: { type: 'platform' } })
}
function asTenant() {
  applyIdentity({ user: { id: 2 }, capabilities: ['sku.read', 'order.write'], data_scope: { type: 'tenant', tenant_id: 7 } })
}
const show = (Comp) => mount(Comp, { global: { plugins: [router] } })
async function press(w, text, nth = 0) {
  const hit = w.findAll('button').filter((b) => b.text().includes(text))
  expect(hit.length, `button ${text}`).toBeGreaterThan(nth)
  await hit[nth].trigger('click')
  await flushPromises()
}
const names = () => calls.map((c) => c[0])

describe('/catalog picks the page by the session', () => {
  it('shows the console shelf to the platform and the shop to a tenant', async () => {
    asConsole()
    const platform = show(Catalog)
    expect(platform.findComponent(ConsoleCatalog).exists()).toBe(true)
    expect(platform.findComponent(PortalShop).exists()).toBe(false)
    platform.unmount()

    asTenant()
    const tenant = show(Catalog)
    expect(tenant.findComponent(PortalShop).exists()).toBe(true)
    expect(tenant.findComponent(ConsoleCatalog).exists()).toBe(false)
    tenant.unmount()
  })
})

describe('ConsoleCatalog', () => {
  it('renders the shelf with management actions and loads once on mount', async () => {
    asConsole()
    const w = show(ConsoleCatalog)
    await flushPromises()
    expect(w.text()).toContain('Workstation')
    expect(w.text()).toContain('上架单品')
    expect(w.text()).toContain('编排套餐')
    expect(w.text()).toContain('下单这套')
    // shelf data. The tenant box searches later and does not preload the list.
    expect(names()).toEqual(['listSKUs', 'listBundles', 'listBundleScenarios', 'catalogTargets'])
    expect(calls.find((c) => c[0] === 'listBundleScenarios')[1]).toEqual([true])
    w.unmount()
  })

  it('opens the SKU editor and saves a new SKU through the API', async () => {
    asConsole()
    const w = show(ConsoleCatalog)
    await flushPromises()
    await press(w, '上架单品')
    // the editor is a lazily loaded chunk
    await vi.waitFor(() => expect(w.find('form.inset-form').exists()).toBe(true))
    await w.findAll('form select')[0].setValue('storage')
    await w.findAll('form select')[0].trigger('change')
    await w.find('input[placeholder="例如 GPU H100 实例"]').setValue('Disk 2')
    await w.find('input[placeholder="sku-gpu-h100"]').setValue('sto-2')
    calls.length = 0
    await w.find('form').trigger('submit')
    await flushPromises()
    const create = calls.find((c) => c[0] === 'createSKU')
    // batch 1A: a new subscription SKU has no price yet, so it starts off the shelf
    expect(create[1][0]).toMatchObject({ sku_code: 'sto-2', name: 'Disk 2', resource_type: 'storage', billing_mode: 'subscription', delivery_ready: false, status: 'off_sale' })
    expect(create[1][0].spec).toEqual({ capacity_gb: 100, stock: 50 })
    expect(w.find('form.inset-form').exists()).toBe(false)
    expect(w.text()).toContain('单品已保存')
    expect(w.text()).toContain('定价')
    expect(names()).toContain('listSKUs') // reloaded after saving
    w.unmount()
  })

  it('opens an order for a tenant picked in the dialog', async () => {
    vi.useFakeTimers()
    asConsole()
    const w = show(ConsoleCatalog)
    await flushPromises()
    await press(w, '下单这套')
    expect(w.find('.checkout-mask').exists()).toBe(true)
    await w.find('.checkout-mask .search-select-trigger').trigger('click')
    const input = document.querySelector('.search-select-query')
    input.value = 'T5'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await vi.advanceTimersByTimeAsync(250)
    await flushPromises()
    const opt = [...document.querySelectorAll('.search-select-option')].find((el) => el.textContent.includes('T5'))
    opt.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
    await flushPromises()
    await press(w, '创建订单')
    const order = calls.find((c) => c[0] === 'createOrder')
    expect(order[1][0]).toEqual({ tenant_id: 5, bundle_id: 10 })
    expect(router.currentRoute.value.path).toBe('/orders')
    w.unmount()
    vi.useRealTimers()
  })
})

describe('PortalShop', () => {
  it('shows deliverable on-sale products only, with no shelf management', async () => {
    asTenant()
    const w = show(PortalShop)
    await flushPromises()
    expect(w.text()).toContain('选这套')
    expect(w.text()).not.toContain('上架单品')
    expect(w.text()).not.toContain('编排套餐')
    expect(w.find('select').exists()).toBe(false) // no on-sale/off-sale filter
    expect(w.find('form.inset-form').exists()).toBe(false)
    await press(w, '单品')
    expect(w.text()).toContain('GPU One')
    expect(w.text()).not.toContain('Old disk') // off sale
    expect(w.text()).not.toContain('Sim net') // not deliverable yet
    expect(w.text()).toContain('立即开通')
    expect(names()).toEqual(['listSKUs', 'listBundles', 'listBundleScenarios', 'catalogTargets'])
    expect(calls.find((c) => c[0] === 'listBundleScenarios')[1]).toEqual([false])
    w.unmount()
  })

  it('orders for the signed-in tenant without asking which one', async () => {
    asTenant()
    const w = show(PortalShop)
    await flushPromises()
    await press(w, '选这套')
    expect(w.text()).not.toContain('开通到哪个租户')
    await press(w, '创建订单')
    expect(calls.find((c) => c[0] === 'createOrder')[1][0]).toEqual({ tenant_id: 7, bundle_id: 10 })
    w.unmount()
  })

  it('walks the compose wizard to a three-item order', async () => {
    asTenant()
    const w = show(PortalShop)
    await flushPromises()
    await press(w, '自由搭配')
    for (let i = 0; i < 3; i++) {
      await w.find('button.sku-card.is-button').trigger('click')
      await press(w, '下一步')
    }
    expect(w.text()).toContain('应付')
    await press(w, '创建订单')
    const body = calls.find((c) => c[0] === 'createOrder')[1][0]
    expect(body.compose).toBe(true)
    expect(body.items.map((i) => i.sku_code)).toEqual(['gpu-1', 'sto-1', 'net-1'])
    w.unmount()
  })
})
