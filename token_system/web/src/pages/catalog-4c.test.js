import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))
vi.mock('../composables/useConfirm', () => ({
  useConfirm: () => ({ ask: async () => true }),
}))

import { applyIdentity, clearSession } from '../auth'
import ConsoleCatalog from './ConsoleCatalog.vue'
import PortalShop from './PortalShop.vue'

const sku = (o) => ({
  id: 1, sku_code: 'x', name: 'X', resource_type: 'compute', billing_mode: 'metered', bill_unit: 'gpu_second',
  delivery_mode: 'provisioned', status: 'on_sale', audience: 'all', delivery_ready: true, deletable: true,
  spec: {}, price: { has_published: true, unit_price: '2', currency: 'CNY' }, bind_hints: [], refs: {}, ...o,
})
const items = [
  sku({ id: 1, sku_code: 'gpu-1', name: 'GPU One', spec: { pool_id: 1, gpu_count: 2, gpu_type: 'A100', model: 'm1', public_model: 'm1' } }),
  sku({ id: 6, sku_code: 'gpu-off', name: 'GPU Retired', status: 'off_sale', spec: { pool_id: 1, gpu_count: 1, gpu_type: 'A100', model: 'm1', public_model: 'm1' } }),
  sku({ id: 2, sku_code: 'sto-1', name: 'Disk', resource_type: 'storage', billing_mode: 'subscription', spec: { capacity_gb: 100, stock: 5 } }),
  sku({ id: 3, sku_code: 'net-1', name: 'Net', resource_type: 'network', billing_mode: 'subscription', spec: { bandwidth_mbps: 1000, stock: 9 } }),
  sku({ id: 4, sku_code: 'sto-off', name: 'Old disk', resource_type: 'storage', billing_mode: 'subscription', status: 'off_sale', spec: { capacity_gb: 10, stock: 1 } }),
]
const bundles = [
  {
    id: 10, name: 'Workstation', status: 'on_sale', scenario_code: 'inference', scenario_name: '推理', duration_months: 3,
    items: [
      { sku_id: 1, sku_code: 'gpu-1', sku_name: 'GPU One', resource_type: 'compute', quantity: '1' },
      { sku_id: 2, sku_code: 'sto-1', sku_name: 'Disk', resource_type: 'storage', quantity: '1' },
    ],
  },
  {
    id: 11, name: 'Storage only', status: 'on_sale', scenario_code: 'inference', scenario_name: '推理', duration_months: 1,
    items: [{ sku_id: 2, sku_code: 'sto-1', sku_name: 'Disk', resource_type: 'storage', quantity: '1' }],
  },
]

let router
let w
beforeEach(() => {
  Element.prototype.scrollIntoView = function () {}
  mocks.listSKUs = vi.fn(async () => ({ items: JSON.parse(JSON.stringify(items)) }))
  mocks.listBundles = vi.fn(async () => ({ items: JSON.parse(JSON.stringify(bundles)) }))
  mocks.listBundleScenarios = vi.fn(async () => ({ items: [{ code: 'inference', name: '推理', summary: '', required_types: [], status: 'active' }] }))
  mocks.catalogTargets = vi.fn(async () => ({ models: ['m1'], pools: [] }))
  mocks.listTenants = vi.fn(async () => ({ items: [] }))
  router = createRouter({
    history: createMemoryHistory(),
    routes: ['/catalog'].map((path) => ({ path, component: { template: '<div />' } })),
  })
  applyIdentity({ user: { id: 1 }, capabilities: ['sku.read', 'sku.write', 'bundle.write', 'order.write', 'tenant.read'], data_scope: { type: 'platform' } })
})
afterEach(() => {
  w?.unmount()
  w = null
  clearSession()
})

async function open(url, Page = ConsoleCatalog) {
  await router.push(url)
  await router.isReady()
  w = mount(Page, { global: { plugins: [router] } })
  await flushPromises()
}
const hasText = (t) => w.text().includes(t)
const statusSelect = () => w.find('select[aria-label="上架状态"]')

describe('catalog deep links (quick search, compute pools page)', () => {
  it('without any parameter nothing changes: the on-sale shelf, empty search box', async () => {
    await open('/catalog')
    expect(w.find('input[placeholder="搜索名称或商品编码"]').element.value).toBe('')
    expect(statusSelect().element.value).toBe('on_sale')
    expect(hasText('GPU One')).toBe(true)
    expect(hasText('GPU Retired')).toBe(false)
    expect(w.find('[data-pool-filter]').exists()).toBe(false)
  })

  it('?q= fills the search box and filters the shelf', async () => {
    await open('/catalog?q=net-1&view=sku')
    expect(w.find('input[placeholder="搜索名称或商品编码"]').element.value).toBe('net-1')
    expect(hasText('Net')).toBe(true)
    expect(hasText('Disk')).toBe(false)
  })

  it('?status=off_sale shows the off-shelf products, which is where a retired SKU is found', async () => {
    await open('/catalog?q=sto-off&status=off_sale&view=sku')
    expect(statusSelect().element.value).toBe('off_sale')
    expect(hasText('Old disk')).toBe(true)
    expect(hasText('Net')).toBe(false)
  })

  it('"全部" in the status box shows on-sale and off-sale together', async () => {
    await open('/catalog?view=sku')
    expect(hasText('Old disk')).toBe(false)
    await statusSelect().setValue('all')
    expect(hasText('Old disk')).toBe(true)
    expect(hasText('Disk')).toBe(true)
    expect(hasText('GPU Retired')).toBe(true)
  })

  it('an unknown ?status= falls back to the on-sale shelf', async () => {
    await open('/catalog?status=bogus')
    expect(statusSelect().element.value).toBe('on_sale')
  })

  it('?pool= shows only SKUs that use that pool and bundles that hold one, with a way back', async () => {
    await open('/catalog?pool=1&status=all')
    expect(w.find('[data-pool-filter]').text()).toContain('算力池 #1')
    expect(hasText('GPU One')).toBe(true)
    expect(hasText('GPU Retired')).toBe(true) // status=all: what the pool page counted
    expect(hasText('Net')).toBe(false)
    expect(hasText('Old disk')).toBe(false)
    expect(hasText('Workstation')).toBe(true) // holds sku 1
    expect(hasText('Storage only')).toBe(false)

    await w.find('[data-pool-filter-clear]').trigger('click')
    await flushPromises()
    expect(w.find('[data-pool-filter]').exists()).toBe(false)
    expect(router.currentRoute.value.query.pool).toBeUndefined()
    expect(hasText('Storage only')).toBe(true)
    expect(hasText('Net')).toBe(true)
  })

  it('a pool nobody uses shows empty lists, not everything', async () => {
    await open('/catalog?pool=99&status=all')
    expect(hasText('GPU One')).toBe(false)
    expect(hasText('Workstation')).toBe(false)
    expect(hasText('没有符合条件')).toBe(true)
  })

  it('a bad ?pool= is ignored', async () => {
    await open('/catalog?pool=abc')
    expect(w.find('[data-pool-filter]').exists()).toBe(false)
    await router.push('/catalog?pool=-3')
    await flushPromises()
    expect(w.find('[data-pool-filter]').exists()).toBe(false)
    expect(hasText('Storage only')).toBe(true)
  })

  it('the same page opened again with other parameters follows them (quick search from /catalog)', async () => {
    await open('/catalog?view=sku')
    expect(hasText('Net')).toBe(true)
    await router.push('/catalog?view=sku&q=sto-1')
    await flushPromises()
    expect(w.find('input[placeholder="搜索名称或商品编码"]').element.value).toBe('sto-1')
    expect(hasText('Net')).toBe(false)
    await router.push('/catalog?view=sku&q=sto-off&status=off_sale')
    await flushPromises()
    expect(statusSelect().element.value).toBe('off_sale')
    expect(hasText('Old disk')).toBe(true)
    await router.push('/catalog?view=sku')
    await flushPromises()
    expect(w.find('input[placeholder="搜索名称或商品编码"]').element.value).toBe('')
    expect(statusSelect().element.value).toBe('on_sale')
  })

  it('the customer shop keeps showing only what is on sale and deliverable', async () => {
    applyIdentity({ user: { id: 2 }, capabilities: ['sku.read', 'order.write'], data_scope: { type: 'tenant', tenant_id: 7 } })
    await open('/catalog?status=all&view=sku', PortalShop)
    expect(hasText('Old disk')).toBe(false)
    expect(hasText('GPU Retired')).toBe(false)
  })
})
