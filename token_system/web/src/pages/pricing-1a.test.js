import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

// Batch 1A: SKU pricing panel, price status on the shelf, the on-sale gate in
// the SKU form, and the price overview page. Only `api` is faked; the pages,
// the dialogs' composables and the toast list are the real ones.

const calls = []
const mocks = {}
const askSpy = vi.fn(async () => true)

vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))
vi.mock('../composables/useConfirm', () => ({
  useConfirm: () => ({ ask: (...a) => askSpy(...a) }),
}))

import { applyIdentity, clearSession } from '../auth'
import { clearToasts, toasts } from '../composables/useToast'
import SkuPricing from '../components/SkuPricing.vue'
import ConsoleCatalog from './ConsoleCatalog.vue'
import Prices from './Prices.vue'
import { menuVisible, registry } from '../ui-registry'

const clone = (v) => JSON.parse(JSON.stringify(v))
function rec(name, fn) {
  return vi.fn(async (...args) => {
    calls.push([name, clone(args)])
    return fn(...args)
  })
}
const names = () => calls.map((c) => c[0])
const callsOf = (n) => calls.filter((c) => c[0] === n)

// ---- a tiny stateful price service ----
let plans
let nextId
const HOUR = 3600_000
function resetPrices(initial = []) {
  plans = initial.map((p) => ({ tenant_id: 0, currency: 'CNY', public_model: 'sto-1', sku_code: 'sto-1', ...p }))
  nextId = 100
}
function installPriceApi() {
  mocks.listPrices = rec('listPrices', (qs) => {
    const code = new URLSearchParams(qs).get('sku_code')
    return { items: plans.filter((p) => !code || p.sku_code === code) }
  })
  mocks.listFX = rec('listFX', () => ({ items: [{ from_ccy: 'USD', to_ccy: 'CNY', rate: '7.2', effective_from: new Date(Date.now() - HOUR).toISOString(), status: 'published' }] }))
  mocks.createPrice = rec('createPrice', (body) => {
    const version = Math.max(0, ...plans.filter((p) => p.public_model === body.public_model).map((p) => p.version)) + 1
    const row = { id: nextId++, version, status: 'draft', tenant_id: 0, ...body }
    plans.push(row)
    return row
  })
  mocks.updatePrice = rec('updatePrice', (id, body) => {
    const row = plans.find((p) => p.id === id)
    Object.assign(row, body)
    return row
  })
  mocks.publishPrice = rec('publishPrice', (id, body) => {
    const row = plans.find((p) => p.id === id)
    row.status = 'published'
    row.effective_from = body?.effective_from || new Date().toISOString()
    if (body?.effective_to) row.effective_to = body.effective_to
    return row
  })
  mocks.retirePrice = rec('retirePrice', (id) => {
    plans.find((p) => p.id === id).status = 'retired'
    return {}
  })
  mocks.restorePrice = rec('restorePrice', (id) => {
    plans.find((p) => p.id === id).status = 'published'
    return {}
  })
  mocks.deletePrice = rec('deletePrice', (id) => {
    plans = plans.filter((p) => p.id !== id)
    return { ok: true }
  })
}

const SKU = { id: 2, sku_code: 'sto-1', name: 'Disk', resource_type: 'storage', billing_mode: 'subscription', bill_unit: 'gb_month', status: 'off_sale' }

function asPlatform(extra = []) {
  applyIdentity({ user: { id: 1 }, capabilities: ['sku.read', 'sku.write', 'price.read', 'price.publish', ...extra], data_scope: { type: 'platform' } })
}
async function open(props = {}) {
  const w = mount(SkuPricing, { props: { sku: SKU, priceStatus: 'unpublished', ...props } })
  await flushPromises()
  return w
}
// a click on a submit button does not submit a form that is not attached to the document in jsdom
async function submitDraft(w) {
  await w.find('form.price-form').trigger('submit')
  await flushPromises()
}
async function press(w, text, nth = 0) {
  const hit = w.findAll('button').filter((b) => b.text().includes(text))
  expect(hit.length, `button ${text}`).toBeGreaterThan(nth)
  await hit[nth].trigger('click')
  await flushPromises()
}

beforeEach(() => {
  Element.prototype.scrollIntoView = function () {}
  askSpy.mockClear()
  askSpy.mockImplementation(async () => true)
  resetPrices()
  installPriceApi()
  asPlatform()
})
afterEach(() => {
  clearSession()
  clearToasts()
  calls.length = 0
})

describe('SkuPricing: create, publish, retire, restore', () => {
  it('walks a new SKU from no price to a published price', async () => {
    const w = await open()
    expect(callsOf('listPrices')[0][1]).toEqual(['sku_code=sto-1'])
    expect(w.text()).toContain('没有生效中的价格')
    expect(w.text()).toContain('GB·月') // the unit comes from the SKU, nobody types it
    expect(w.text()).toContain('包月商品没有价格时不能上架')

    await w.find('#sp-unit').setValue('10')
    await press(w, '保存并发布')

    // one confirmation with the price and its consequence, then create + publish
    expect(askSpy).toHaveBeenCalledTimes(1)
    const opts = askSpy.mock.calls[0][0]
    expect(opts.level).toBe('caution')
    expect(opts.message).toContain('CNY 10')
    expect(opts.impact.join()).toContain('立即生效')
    expect(callsOf('createPrice')[0][1][0]).toEqual({
      public_model: 'sto-1', sku_code: 'sto-1', currency: 'CNY', input_price: '0', output_price: '0', unit_price: '10',
    })
    expect(callsOf('publishPrice')[0][1]).toEqual([100, {}])
    expect(names().indexOf('publishPrice')).toBeGreaterThan(names().indexOf('createPrice'))

    // the panel now shows the price in force and tells the page to reload
    expect(w.text()).toContain('当前生效价（v1）')
    expect(w.text()).toContain('生效中')
    expect(w.emitted('changed')).toHaveLength(1)
    expect(toasts.some((t) => t.kind === 'success' && t.message.includes('已发布 v1'))).toBe(true)
    w.unmount()
  })

  it('saves a draft without publishing, edits it, and deletes it', async () => {
    const w = await open()
    await w.find('#sp-unit').setValue('5')
    await submitDraft(w)
    expect(callsOf('createPrice')).toHaveLength(1)
    expect(callsOf('publishPrice')).toHaveLength(0)
    expect(askSpy).not.toHaveBeenCalled()
    expect(w.text()).toContain('草稿')
    expect(w.text()).toContain('没有生效中的价格')
    expect(w.emitted('changed')).toBeUndefined() // a draft changes no status

    await press(w, '编辑')
    expect(w.find('#sp-unit').element.value).toBe('5')
    await w.find('#sp-unit').setValue('6')
    await submitDraft(w)
    expect(callsOf('updatePrice')[0][1]).toEqual([100, expect.objectContaining({ unit_price: '6' })])

    await press(w, '删除')
    expect(askSpy.mock.calls[0][0].title).toBe('删除草稿')
    expect(callsOf('deletePrice')[0][1]).toEqual([100])
    expect(w.text()).toContain('还没有任何版本')
    w.unmount()
  })

  it('refuses a zero or malformed price before calling the server', async () => {
    const w = await open()
    await w.find('#sp-unit').setValue('0')
    await submitDraft(w)
    expect(w.text()).toContain('必须大于 0')
    await w.find('#sp-unit').setValue('abc')
    await press(w, '保存并发布')
    expect(w.text()).toContain('单价需为数字')
    expect(callsOf('createPrice')).toHaveLength(0)
    expect(askSpy).not.toHaveBeenCalled()
    w.unmount()
  })

  it('does nothing when the confirmation is declined', async () => {
    askSpy.mockImplementation(async () => false)
    const w = await open()
    await w.find('#sp-unit').setValue('10')
    await press(w, '保存并发布')
    expect(callsOf('createPrice')).toHaveLength(0)
    expect(callsOf('publishPrice')).toHaveLength(0)
    w.unmount()
  })

  it('shows a version published for later as "即将生效", not as the price in force', async () => {
    const w = await open()
    await w.find('#sp-unit').setValue('10')
    const later = new Date(Date.now() + 24 * HOUR)
    const pad = (n) => String(n).padStart(2, '0')
    const local = `${later.getFullYear()}-${pad(later.getMonth() + 1)}-${pad(later.getDate())}T${pad(later.getHours())}:${pad(later.getMinutes())}`
    await w.find('#sp-from').setValue(local)
    await press(w, '保存并发布')
    expect(askSpy.mock.calls[0][0].impact.join()).toContain('起生效')
    const sent = callsOf('publishPrice')[0][1][1]
    expect(Date.parse(sent.effective_from)).toBe(Date.parse(local))
    expect(w.text()).toContain('没有生效中的价格')
    expect(w.text()).toContain('即将生效：v1')
    w.unmount()
  })

  it('publishes a limited-time price with an end, and shows ended versions as such', async () => {
    resetPrices([
      { id: 1, version: 1, status: 'published', unit_price: '8.00000000', effective_from: new Date(Date.now() - 48 * HOUR).toISOString() },
    ])
    const w = await open({ priceStatus: 'published' })
    const pad = (n) => String(n).padStart(2, '0')
    const localIn = (ms) => {
      const d = new Date(Date.now() + ms)
      return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
    }
    await w.find('#sp-unit').setValue('5')
    // an end that is not in the future is refused in the form, before any request
    await w.find('#sp-to').setValue(localIn(-HOUR))
    await press(w, '保存并发布')
    expect(w.text()).toContain('失效时间必须晚于')
    expect(callsOf('createPrice')).toHaveLength(0)
    expect(askSpy).not.toHaveBeenCalled()

    const end = localIn(2 * HOUR)
    await w.find('#sp-to').setValue(end)
    await press(w, '保存并发布')
    expect(askSpy.mock.calls[0][0].impact.join()).toContain('自动失效')
    const sent = callsOf('publishPrice')[0][1][1]
    expect(Date.parse(sent.effective_to)).toBe(Date.parse(end))
    expect(sent.effective_from).toBeUndefined()
    // the promo is in force and the table has a column for its end
    expect(w.text()).toContain('当前生效价（v2）')
    expect(w.text()).toContain('失效时间')
    expect(w.text()).toContain('止（之后回到更早的已发布版本')

    // once the window has closed the base price is back and the promo says so
    plans.find((p) => p.id === 100).effective_to = new Date(Date.now() - 1000).toISOString()
    w.unmount()
    const w2 = await open({ priceStatus: 'published' })
    expect(w2.text()).toContain('当前生效价（v1）')
    expect(w2.find('[data-plan="100"]').text()).toContain('已过有效期')
    w2.unmount()
  })

  it('retires the version in force and says what happens to the price', async () => {
    resetPrices([
      { id: 1, version: 1, status: 'published', unit_price: '8.00000000', effective_from: new Date(Date.now() - 48 * HOUR).toISOString() },
      { id: 2, version: 2, status: 'published', unit_price: '10.00000000', effective_from: new Date(Date.now() - HOUR).toISOString() },
    ])
    const w = await open({ priceStatus: 'published' })
    expect(w.text()).toContain('当前生效价（v2）')

    // v2 is in force: retiring it falls back to v1
    const row = w.find('tr[data-plan="2"]')
    await row.findAll('button').find((b) => b.text() === '下线').trigger('click')
    await flushPromises()
    const first = askSpy.mock.calls[0][0]
    expect(first.level).toBe('caution')
    expect(first.impact.join()).toContain('回到 v1')
    expect(callsOf('retirePrice')[0][1]).toEqual([2])
    expect(w.text()).toContain('当前生效价（v1）')

    // retire the last one: the warning says the SKU is left without a price
    await w.find('tr[data-plan="1"]').findAll('button').find((b) => b.text() === '下线').trigger('click')
    await flushPromises()
    expect(askSpy.mock.calls[1][0].impact.join()).toContain('没有价格')
    expect(w.text()).toContain('没有生效中的价格')

    // and restore brings it back
    await w.find('tr[data-plan="2"]').findAll('button').find((b) => b.text() === '恢复').trigger('click')
    await flushPromises()
    expect(askSpy.mock.calls[2][0].title).toBe('恢复价格')
    expect(callsOf('restorePrice')[0][1]).toEqual([2])
    expect(w.text()).toContain('当前生效价（v2）')
    expect(w.emitted('changed')).toHaveLength(3)
    w.unmount()
  })

  it('keeps the public_model earlier versions use, so the version counter continues', async () => {
    resetPrices([{ id: 1, version: 1, status: 'published', public_model: 'old-code', unit_price: '8.00000000', effective_from: new Date(Date.now() - HOUR).toISOString() }])
    const w = await open({ priceStatus: 'published' })
    await w.find('#sp-unit').setValue('9')
    await submitDraft(w)
    expect(callsOf('createPrice')[0][1][0].public_model).toBe('old-code')
    expect(w.text()).toContain('v2')
    w.unmount()
  })

  it('ignores tenant-specific prices', async () => {
    resetPrices([
      { id: 1, version: 1, status: 'published', unit_price: '8.00000000', effective_from: new Date(Date.now() - HOUR).toISOString() },
      { id: 2, version: 1, status: 'published', tenant_id: 9, unit_price: '1.00000000', effective_from: new Date(Date.now() - HOUR).toISOString() },
    ])
    const w = await open({ priceStatus: 'published' })
    expect(w.findAll('tbody tr')).toHaveLength(1)
    expect(w.text()).toContain('8')
    w.unmount()
  })

  it('warns that a non-CNY price is not converted at checkout, and shows the rate', async () => {
    const w = await open()
    expect(w.text()).not.toContain('不做换汇')
    await w.find('#sp-ccy').setValue('USD')
    expect(w.text()).toContain('不做换汇')
    expect(w.text()).toContain('1 USD = 7.2 CNY')
    w.unmount()
  })

  it('previews unit price x quantity for the price in force and the draft', async () => {
    resetPrices([{ id: 1, version: 1, status: 'published', unit_price: '10.00000000', effective_from: new Date(Date.now() - HOUR).toISOString() }])
    const w = await open({ priceStatus: 'published' })
    await w.find('#sp-qty').setValue('3')
    expect(w.find('[data-quote="current"]').text()).toContain('3 × 10 = CNY 30')
    expect(w.find('[data-quote="draft"]').exists()).toBe(false)
    await w.find('#sp-unit').setValue('12.5')
    expect(w.find('[data-quote="draft"]').text()).toContain('3 × 12.5 = CNY 37.5')
    w.unmount()
  })

  it('a failed write is a Toast and leaves the panel usable; a failed load is an inline banner', async () => {
    const w = await open()
    mocks.createPrice = rec('createPrice', () => { throw Object.assign(new Error('boom'), { status: 500, code: 'INTERNAL_ERROR', request_id: 'req-12345678' }) })
    await w.find('#sp-unit').setValue('10')
    await press(w, '保存并发布')
    expect(toasts.some((t) => t.kind === 'error' && t.requestId === 'req-12345678')).toBe(true)
    expect(w.find('#sp-unit').exists()).toBe(true)
    w.unmount()

    mocks.listPrices = rec('listPrices', () => { throw new Error('读取失败了') })
    const broken = await open()
    expect(broken.find('.alert.err').text()).toContain('读取失败了')
    broken.unmount()
  })

  it('hides the write controls without price.publish but still lists versions', async () => {
    resetPrices([{ id: 1, version: 1, status: 'published', unit_price: '8.00000000', effective_from: new Date(Date.now() - HOUR).toISOString() }])
    applyIdentity({ user: { id: 1 }, capabilities: ['price.read'], data_scope: { type: 'platform' } })
    const w = await open({ priceStatus: 'published' })
    expect(w.text()).toContain('当前生效价')
    expect(w.find('#sp-unit').exists()).toBe(false)
    expect(w.findAll('button').some((b) => ['下线', '发布', '恢复'].includes(b.text()))).toBe(false)
    w.unmount()
  })
})

// ---- the shelf ----

const sku = (o) => ({
  id: 1, sku_code: 'x', name: 'X', resource_type: 'storage', billing_mode: 'subscription', bill_unit: 'gb_month',
  delivery_mode: 'provisioned', status: 'on_sale', audience: 'all', delivery_ready: true, deletable: true,
  spec: { capacity_gb: 10, stock: 1 }, price: { has_published: false }, bind_hints: [], refs: {}, price_status: 'unpublished', ...o,
})
const shelf = [
  sku({ id: 1, sku_code: 'p-1', name: 'Pub', price_status: 'published', price: { has_published: true, unit_price: '2', currency: 'CNY' } }),
  sku({ id: 2, sku_code: 's-1', name: 'Sched', price_status: 'scheduled' }),
  sku({ id: 3, sku_code: 'e-1', name: 'Expired', price_status: 'expired' }),
  sku({ id: 4, sku_code: 'u-1', name: 'Unpub', price_status: 'unpublished' }),
]
let router
function installCatalogApi(items = shelf) {
  mocks.listSKUs = rec('listSKUs', () => ({ items: clone(items) }))
  mocks.listBundles = rec('listBundles', () => ({ items: [] }))
  mocks.listBundleScenarios = rec('listBundleScenarios', () => ({ items: [] }))
  mocks.catalogTargets = rec('catalogTargets', () => ({ models: [], pools: [] }))
  mocks.listTenants = rec('listTenants', () => ({ items: [] }))
  mocks.updateSKU = rec('updateSKU', () => ({}))
  mocks.createSKU = rec('createSKU', () => ({}))
}
async function mountShelf(path = '/catalog') {
  router = createRouter({
    history: createMemoryHistory(),
    routes: ['/catalog', '/orders', '/routes', '/compute/pools', '/prices'].map((p) => ({ path: p, component: { template: '<div />' } })),
  })
  await router.push(path)
  await router.isReady()
  const w = mount(ConsoleCatalog, { global: { plugins: [router] } })
  await flushPromises()
  return w
}
const cardNames = (w) => w.findAll('.sku-card .account-name').map((n) => n.text())

describe('shelf price status', () => {
  beforeEach(() => installCatalogApi())

  it('shows a price badge on every card and filters by each of the four statuses', async () => {
    const w = await mountShelf()
    expect(cardNames(w)).toEqual(['Pub', 'Sched', 'Expired', 'Unpub'])
    expect(w.findAll('[data-price-status]').map((b) => b.text())).toEqual(['价格已发布', '价格即将生效', '价格已过期', '价格未发布'])

    const select = w.find('select[aria-label="价格状态"]')
    expect(select.findAll('option').map((o) => o.text())).toEqual(['全部', '已发布（1）', '即将生效（1）', '已过期（1）', '未发布（1）'])
    for (const [value, name] of [['published', 'Pub'], ['scheduled', 'Sched'], ['expired', 'Expired'], ['unpublished', 'Unpub']]) {
      await select.setValue(value)
      expect(cardNames(w)).toEqual([name])
    }
    await select.setValue('')
    expect(cardNames(w)).toHaveLength(4)
    w.unmount()
  })

  it('combines the price filter with the search box and says so when nothing matches', async () => {
    const w = await mountShelf()
    await w.find('select[aria-label="价格状态"]').setValue('expired')
    await w.find('input[placeholder="搜索名称或商品编码"]').setValue('Pub')
    expect(cardNames(w)).toEqual([])
    expect(w.text()).toContain('没有符合条件的单品')
    w.unmount()
  })

  it('opens the pricing panel from the card and loads that SKU\'s versions', async () => {
    asPlatform()
    const w = await mountShelf()
    await press(w, '定价', 1) // the second card: Sched
    await vi.waitFor(() => expect(w.find('.sku-pricing').exists()).toBe(true))
    expect(w.find('.sku-pricing').text()).toContain('Sched')
    expect(callsOf('listPrices')[0][1]).toEqual(['sku_code=s-1'])
    expect(w.find('form.inset-form:not(.price-form)').exists()).toBe(false) // the SKU form stays closed
    w.unmount()
  })

  it('refreshes the list when the panel changes a price, so the badge follows', async () => {
    asPlatform()
    const w = await mountShelf()
    resetPrices()
    await press(w, '定价', 3) // Unpub
    await vi.waitFor(() => expect(w.find('.sku-pricing').exists()).toBe(true))
    calls.length = 0
    await w.find('#sp-unit').setValue('10')
    await press(w, '保存并发布')
    expect(names()).toContain('listSKUs')
    w.unmount()
  })

  it('opens the panel for /catalog?pricing=<sku_code> once the list has loaded', async () => {
    asPlatform()
    const w = await mountShelf('/catalog?pricing=u-1')
    await vi.waitFor(() => expect(w.find('.sku-pricing').exists()).toBe(true))
    expect(w.find('.sku-pricing').text()).toContain('Unpub')
    w.unmount()

    const missing = await mountShelf('/catalog?pricing=nope')
    expect(missing.text()).toContain('没有找到商品 nope')
    expect(missing.find('.sku-pricing').exists()).toBe(false)
    missing.unmount()
  })

  it('re-listing a SKU the server refuses for lack of a price shows the reason and opens the panel', async () => {
    asPlatform()
    mocks.updateSKU = rec('updateSKU', () => {
      throw Object.assign(new Error('包月商品「u-1」需要先发布价格才能上架（当前价格状态：未发布）。'), { status: 400, code: 'SKU_PRICE_MISSING', request_id: '' })
    })
    installCatalogApi([sku({ id: 4, sku_code: 'u-1', name: 'Unpub', status: 'off_sale', price_status: 'unpublished' })])
    mocks.updateSKU = rec('updateSKU', () => {
      throw Object.assign(new Error('包月商品「u-1」需要先发布价格才能上架（当前价格状态：未发布）。'), { status: 400, code: 'SKU_PRICE_MISSING', request_id: '' })
    })
    const w = await mountShelf()
    await w.find('select[aria-label="状态"], .inline-filter select').setValue('off_sale')
    await press(w, '重新上架')
    const toast = toasts.find((t) => t.kind === 'error')
    expect(toast.message).toContain('需要先发布价格')
    expect(toast.hint).toContain('定价')
    await vi.waitFor(() => expect(w.find('.sku-pricing').exists()).toBe(true))
    w.unmount()
  })
})

describe('SKU form: the on-sale gate', () => {
  async function openEditor(items) {
    installCatalogApi(items)
    asPlatform()
    const w = await mountShelf()
    await w.find('.inline-filter select').setValue('off_sale')
    await press(w, '编辑')
    await vi.waitFor(() => expect(w.find('form.inset-form').exists()).toBe(true))
    return w
  }
  const statusSelect = (w) => w.findAll('form select').find((s) => s.findAll('option').some((o) => o.text() === '在售'))

  it('blocks listing a subscription SKU without a price, in the form and before any request', async () => {
    const w = await openEditor([sku({ id: 4, sku_code: 'u-1', name: 'Unpub', status: 'off_sale', price_status: 'unpublished' })])
    expect(w.find('[data-price-hint]').exists()).toBe(false)
    await statusSelect(w).setValue('on_sale')
    expect(w.find('[data-price-hint]').text()).toContain('价格状态：未发布')
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(callsOf('updateSKU')).toHaveLength(0)
    expect(w.text()).toContain('请先在「定价」里发布价格')
    // "去定价" opens the panel while the form stays open
    await press(w, '去定价')
    await vi.waitFor(() => expect(w.find('.sku-pricing').exists()).toBe(true))
    expect(w.find('form.inset-form:not(.price-form)').exists()).toBe(true)
    w.unmount()
  })

  it('lets it through once the price is published, and when it was already on sale', async () => {
    const ok = await openEditor([sku({ id: 4, sku_code: 'p-1', name: 'Pub', status: 'off_sale', price_status: 'published' })])
    await statusSelect(ok).setValue('on_sale')
    expect(ok.find('[data-price-hint]').exists()).toBe(false)
    await ok.find('form').trigger('submit')
    await flushPromises()
    expect(callsOf('updateSKU')[0][1][1]).toMatchObject({ status: 'on_sale' })
    ok.unmount()

    // an SKU already on sale is never blocked by a missing price (the server does not either)
    installCatalogApi([sku({ id: 5, sku_code: 'u-2', name: 'Live', status: 'on_sale', price_status: 'expired' })])
    asPlatform()
    const live = await mountShelf()
    await press(live, '编辑')
    await vi.waitFor(() => expect(live.find('form.inset-form').exists()).toBe(true))
    expect(live.find('[data-price-hint]').exists()).toBe(false)
    calls.length = 0
    await live.find('form').trigger('submit')
    await flushPromises()
    expect(callsOf('updateSKU')).toHaveLength(1)
    live.unmount()
  })

  it('starts a new storage SKU off the shelf, with the hint, and leaves the final check to the server', async () => {
    installCatalogApi()
    asPlatform()
    const w = await mountShelf()
    await press(w, '上架单品')
    await vi.waitFor(() => expect(w.find('form.inset-form').exists()).toBe(true))
    await w.findAll('form select')[0].setValue('storage')
    await w.findAll('form select')[0].trigger('change')
    expect(statusSelect(w).element.value).toBe('off_sale')
    expect(w.find('[data-price-hint]').exists()).toBe(false)

    await statusSelect(w).setValue('on_sale')
    expect(w.find('[data-price-hint]').text()).toContain('先保存为下架')
    expect(w.find('[data-price-hint]').text()).not.toContain('去定价') // nothing to price before it exists

    // asking for on_sale anyway reaches the server, which owns the final answer
    await w.find('input[placeholder="例如 GPU H100 实例"]').setValue('Disk 9')
    await w.find('input[placeholder="sku-gpu-h100"]').setValue('sto-9')
    mocks.createSKU = rec('createSKU', () => {
      throw Object.assign(new Error('包月商品「sto-9」需要先发布价格才能上架（当前价格状态：未发布）。'), { status: 400, code: 'SKU_PRICE_MISSING' })
    })
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(callsOf('createSKU')[0][1][0]).toMatchObject({ status: 'on_sale', sku_code: 'sto-9' })
    expect(w.text()).toContain('需要先发布价格才能上架')
    expect(w.find('form.inset-form').exists()).toBe(true) // the form stays open for a fix
    w.unmount()
  })

  it('a GPU (metered) SKU is not gated', async () => {
    const w = await openEditor([sku({ id: 6, sku_code: 'g-1', name: 'GPU', resource_type: 'compute', billing_mode: 'metered', bill_unit: 'gpu_second', status: 'off_sale', spec: { pool_id: 1, gpu_count: 1, model: 'm1', public_model: 'm1' } })])
    await statusSelect(w).setValue('on_sale')
    expect(w.find('[data-price-hint]').exists()).toBe(false)
    w.unmount()
  })
})

// ---- the overview page ----

describe('Prices overview', () => {
  const effective = [
    { id: 1, public_model: 'sto-1', sku_code: 'sto-1', currency: 'CNY', unit_price: '10.00000000', version: 2, effective_from: '2026-11-01T00:00:00Z' },
    { id: 2, public_model: 'demo-gpu', currency: 'CNY', input_price: '0.00200000', output_price: '0.00800000', version: 1, effective_from: '2026-11-01T00:00:00Z' },
  ]
  beforeEach(() => {
    mocks.effectivePrices = rec('effectivePrices', () => ({ items: effective }))
    mocks.listSKUs = rec('listSKUs', () => ({ items: [sku({ sku_code: 'sto-1', name: 'Disk' })] }))
    router = createRouter({
      history: createMemoryHistory(),
      routes: ['/prices', '/catalog', '/routes'].map((p) => ({ path: p, component: { template: '<div />' } })),
    })
  })

  async function show() {
    await router.push('/prices')
    await router.isReady()
    const w = mount(Prices, { global: { plugins: [router] } })
    await flushPromises()
    return w
  }

  it('lists product and model prices, filters them, and links to where each is edited', async () => {
    asPlatform()
    const w = await show()
    expect(w.findAll('tbody tr')).toHaveLength(2)
    expect(w.text()).toContain('Disk')
    expect(w.text()).toContain('GB·月')
    expect(w.text()).toContain('输入 0.002 · 输出 0.008')

    const tab = (label) => w.findAll('[role="tab"]').find((b) => b.text().startsWith(label))
    expect(tab('全部').text()).toContain('2')
    await tab('商品价').trigger('click')
    expect(w.findAll('tbody tr')).toHaveLength(1)
    expect(w.find('a[href="/catalog?pricing=sto-1"]').exists()).toBe(true)
    await tab('模型价').trigger('click')
    expect(w.find('a[href="/routes"]').exists()).toBe(true)

    await tab('全部').trigger('click')
    await w.find('input[placeholder="搜索名称或编码"]').setValue('demo')
    expect(w.findAll('tbody tr')).toHaveLength(1)
    await w.find('input[placeholder="搜索名称或编码"]').setValue('zzz')
    expect(w.text()).toContain('没有符合条件的价格')
    w.unmount()
  })

  it('shows a load failure as a banner, and works without sku.read (codes instead of names)', async () => {
    applyIdentity({ user: { id: 1 }, capabilities: ['price.read'], data_scope: { type: 'platform' } })
    const w = await show()
    expect(callsOf('listSKUs')).toHaveLength(0)
    expect(w.text()).toContain('sto-1')
    w.unmount()

    mocks.effectivePrices = rec('effectivePrices', () => { throw new Error('价格服务不可用') })
    const broken = await show()
    expect(broken.find('.alert.err').text()).toContain('价格服务不可用')
    broken.unmount()
  })
})

describe('menu entry', () => {
  it('registers the price overview for the console with price.read, not for customers', () => {
    const entry = registry.find((p) => p.path === '/prices')
    expect(entry).toBeTruthy()
    expect(entry.caps).toEqual(['price.read'])
    expect(entry.menu).toBe(true)
    expect(menuVisible(entry, 'platform')).toBe(true)
    expect(menuVisible(entry, 'tenant')).toBe(false)
  })
})
