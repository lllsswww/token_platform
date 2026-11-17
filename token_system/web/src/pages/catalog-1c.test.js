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
import { sellableRows, stockState } from '../catalog-util'
import { describeError } from '../error-codes'
import CatalogSkuEditor from '../components/CatalogSkuEditor.vue'
import CatalogSkuCard from '../components/CatalogSkuCard.vue'
import ConsoleCatalog from './ConsoleCatalog.vue'

const sku = (o) => ({
  id: 1, sku_code: 'x', name: 'X', resource_type: 'storage', billing_mode: 'subscription', bill_unit: 'gb_month',
  delivery_mode: 'provisioned', status: 'on_sale', audience: 'all', delivery_ready: true, deletable: true,
  spec: { capacity_gb: 100 }, price: { has_published: true, unit_price: '2', currency: 'CNY' }, bind_hints: [], refs: {}, ...o,
})
const inv = (o) => ({ kind: 'storage', capacity: 0, used: 0, available: 0, source: 'report', ...o })

describe('stockState: unknown stock is not sold out', () => {
  it('legacy counters keep the old text', () => {
    const s = stockState({ inventory: { capacity: 5, available: 3 } })
    expect(s).toMatchObject({ kind: 'ok', text: '还可卖 3 / 5' })
    expect(stockState({ inventory: { capacity: 5, available: 0 } })).toMatchObject({ kind: 'soldout', text: '售罄' })
    expect(stockState({ inventory: { unlimited: true } }).kind).toBe('none')
    expect(stockState({}).kind).toBe('none')
  })
  it('report mode separates unreported / stale / unavailable from sold out', () => {
    expect(stockState({ inventory: inv({ available: 4 }) })).toMatchObject({ kind: 'ok', text: '实时可售 4 份' })
    expect(stockState({ inventory: inv({ available: 0 }) }).kind).toBe('soldout')
    expect(stockState({ inventory: inv({ state: 'unreported' }) })).toMatchObject({ kind: 'unreported', text: '库存未上报', blocks: true })
    expect(stockState({ inventory: inv({ state: 'stale' }) })).toMatchObject({ kind: 'stale', text: '库存已过期' })
    expect(stockState({ inventory: inv({ state: 'unavailable' }) }).text).toBe('库存暂不可用')
  })
})

describe('sellableRows', () => {
  const briefs = [
    { cluster_ref: 'a', name: 'ssd', accounting: 'observed', state: 'ok', sellable: 150 },
    { cluster_ref: 'b', name: 'ssd', accounting: 'quota', overcommit_ratio: 1.2, state: 'ok', sellable: 150 },
    { cluster_ref: 'c', name: 'ssd', accounting: 'observed', state: 'stale', sellable: 900 },
  ]
  it('floors per target, sums, and leaves a stale target unknown (null, not 0)', () => {
    const r = sellableRows(briefs, 100)
    expect(r.rows.map((x) => x.units)).toEqual([1, 1, null])
    expect(r.total).toBe(2)
    expect(r.anyLive).toBe(true)
    expect(r.rows[1]).toMatchObject({ accounting: '配额', overcommit: 1.2 })
    expect(r.rows[2].stateText).toBe('已过期')
  })
  it('nothing fresh: anyLive is false; no targets: empty', () => {
    expect(sellableRows([briefs[2]], 100).anyLive).toBe(false)
    expect(sellableRows([], 100)).toMatchObject({ rows: [], total: 0, anyLive: false })
    expect(sellableRows(briefs, 0).anyLive).toBe(false)
  })
})

describe('error codes', () => {
  it('the two inventory refusals say "not sold out"', () => {
    expect(describeError({ code: 'INVENTORY_UNREPORTED', message: '没有上报' }).hint).toContain('不是售罄')
    // 1G: no cluster can sell every resource of the order; the server text names what is missing
    const joint = describeError({ code: 'NO_JOINT_CLUSTER', message: '集群 A 缺 存储（sto-100，该集群没有这类资源）' })
    expect(joint.message).toContain('集群 A 缺 存储')
    expect(joint.hint).toContain('集群')
    expect(describeError({ code: 'INVENTORY_STALE', message: '已过期' }).hint).toContain('不是售罄')
    expect(describeError({ code: 'INVENTORY_STALE', message: '已过期' }).message).toBe('已过期')
  })
})

describe('SKU card', () => {
  it('shows a warning badge for unreported stock and a different one for sold out', () => {
    const card = (inventory) => mount(CatalogSkuCard, { props: { item: sku({ inventory }) }, global: { stubs: { Can: { template: '<span><slot /></span>' } } } })
    const un = card(inv({ state: 'unreported' }))
    expect(un.find('[data-stock-kind="unreported"]').text()).toContain('库存未上报')
    expect(un.text()).not.toContain('售罄')
    const stale = card(inv({ state: 'stale' }))
    expect(stale.find('[data-stock-kind="stale"]').text()).toContain('库存已过期')
    expect(stale.text()).not.toContain('售罄')
    const sold = card(inv({ available: 0 }))
    expect(sold.find('[data-stock-kind="soldout"]').text()).toContain('售罄')
    expect(card(inv({ available: 3 })).text()).toContain('实时可售 3 份')
    expect(card(undefined).find('[data-stock]').exists()).toBe(false)
  })
})

describe('SKU form', () => {
  const targets = (source) => ({
    models: [], pools: [], inventory_source: source,
    storage: [
      { cluster_ref: 'a', name: 'ssd', accounting: 'observed', state: 'ok', sellable: 150 },
      { cluster_ref: 'b', name: 'ssd', accounting: 'quota', overcommit_ratio: 1.5, state: 'stale', sellable: 150 },
    ],
    network: [],
  })
  beforeEach(() => {
    applyIdentity({ user: { id: 1 }, capabilities: ['sku.read', 'sku.write'], data_scope: { type: 'platform' } })
    mocks.createSKU = vi.fn(async () => ({}))
    mocks.updateSKU = vi.fn(async () => ({}))
  })
  afterEach(() => clearSession())
  const mountEditor = (source, item) => mount(CatalogSkuEditor, {
    props: { item, targets: targets(source) },
    global: { stubs: { SearchSelect: true, 'router-link': true } },
  })

  it('report mode: the stock input becomes a read-only list and no stock is sent', async () => {
    const w = mountEditor('report', sku({ spec: { capacity_gb: 100, stock: 7 } }))
    expect(w.find('[data-live-stock]').exists()).toBe(true)
    expect(w.find('[data-live-total]').text()).toBe('1 份')
    const rows = w.findAll('[data-live-row]').map((r) => r.text())
    expect(rows).toHaveLength(2)
    expect(rows[0]).toContain('1 份')
    expect(rows[1]).toContain('已过期')
    expect(rows[1]).toContain('不是售罄')
    expect(w.findAll('input[type="number"]').some((i) => i.element.min === '0')).toBe(false)
    await w.find('form').trigger('submit')
    await flushPromises()
    const body = mocks.updateSKU.mock.calls[0][1]
    expect(body.spec).toEqual({ capacity_gb: 100 })
    expect('stock' in body.spec).toBe(false)
  })

  it('legacy mode keeps the stock input and sends stock', async () => {
    const w = mountEditor('legacy', sku({ spec: { capacity_gb: 100, stock: 7 } }))
    expect(w.find('[data-live-stock]').exists()).toBe(false)
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(mocks.updateSKU.mock.calls[0][1].spec).toEqual({ capacity_gb: 100, stock: 7 })
  })

  it('report mode with no reporting target says so', () => {
    const w = mount(CatalogSkuEditor, {
      props: { item: sku(), targets: { models: [], pools: [], inventory_source: 'report', storage: [], network: [] } },
      global: { stubs: { SearchSelect: true, 'router-link': true } },
    })
    expect(w.find('[data-live-total]').text()).toBe('库存未上报或已过期')
    expect(w.find('[data-live-empty]').exists()).toBe(true)
  })
})

describe('shop shelf in report mode', () => {
  let w
  let router
  beforeEach(() => {
    Element.prototype.scrollIntoView = function () {}
    const items = [
      sku({ id: 2, sku_code: 'sto-un', name: 'Disk unreported', inventory: inv({ state: 'unreported' }) }),
      sku({ id: 3, sku_code: 'sto-ok', name: 'Disk ok', inventory: inv({ available: 2 }) }),
      sku({ id: 4, sku_code: 'sto-0', name: 'Disk empty', inventory: inv({ available: 0 }) }),
    ]
    mocks.listSKUs = vi.fn(async () => ({ items }))
    mocks.listBundles = vi.fn(async () => ({ items: [] }))
    mocks.listBundleScenarios = vi.fn(async () => ({ items: [] }))
    mocks.catalogTargets = vi.fn(async () => ({ models: [], pools: [], inventory_source: 'report', storage: [], network: [] }))
    mocks.listTenants = vi.fn(async () => ({ items: [] }))
    router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/catalog', component: { template: '<div />' } }] })
    applyIdentity({ user: { id: 1 }, capabilities: ['sku.read', 'sku.write', 'order.write'], data_scope: { type: 'platform' } })
  })
  afterEach(() => {
    w?.unmount()
    clearSession()
  })

  it('unreported is labelled and blocks ordering with its own reason; sold out stays "售罄"; a report-mode SKU without `stock` is still configured', async () => {
    await router.push('/catalog?view=sku')
    await router.isReady()
    w = mount(ConsoleCatalog, { global: { plugins: [router] } })
    await flushPromises()
    const cards = w.findAll('.sku-card')
    const byName = (n) => cards.find((c) => c.text().includes(n))
    expect(byName('Disk unreported').find('[data-stock-kind="unreported"]').exists()).toBe(true)
    expect(byName('Disk unreported').text()).toContain('不是售罄')
    expect(byName('Disk unreported').text()).not.toContain('还没配齐')
    expect(byName('Disk ok').text()).toContain('实时可售 2 份')
    expect(byName('Disk empty').find('[data-stock-kind="soldout"]').exists()).toBe(true)
    expect(byName('Disk empty').find('[data-stock-kind="unreported"]').exists()).toBe(false)
  })
})