import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))
vi.mock('vue-router', () => ({
  useRoute: () => ({ query: {} }),
  useRouter: () => ({ replace: () => {}, push: () => {} }),
}))

const downloads = []
vi.mock('../csv-export', () => ({
  downloadCSV: (base, columns, rows) => downloads.push({ base, columns, rows }),
}))

import { applyIdentity, clearSession } from '../auth'
import { dateTimeText } from '../export-range'
import Usage from './Usage.vue'
import Orders from './Orders.vue'
import Recharges from './Recharges.vue'
import BillingDetails from './BillingDetails.vue'

// The customer portal's CSV export. Usage, orders and recharges get the
// date-range panel (Ledger.vue is not reachable from any route, so it has none); the usage bill (BillingDetails) already picks its days with
// its own query form and only needed a safe writer and an honest file name.
//
// These lists read `to` as INCLUSIVE, so for the end day 11-05 the page must ask
// for 11-05 23:59:59.999 (not 11-06 00:00:00), or a row stamped exactly at
// midnight would be in two days' files.
const local = (y, m, d) => new Date(y, m - 1, d, 0, 0, 0)
const FROM = local(2026, 11, 4).toISOString()
const TO = new Date(local(2026, 11, 6).getTime() - 1).toISOString()

let wrapper
beforeEach(() => {
  downloads.length = 0
  for (const k of Object.keys(mocks)) delete mocks[k]
  applyIdentity({
    user: { id: 1, name: 'cust' },
    capabilities: ['ledger.read', 'usage.read', 'order.read', 'order.write', 'recharge.read', 'recharge.write', 'invoice.read'],
    data_scope: { type: 'tenant', tenant_id: 7 },
  })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  clearSession()
})

async function mountPage(Page, props = {}) {
  wrapper = mount(Page, { props, attachTo: document.body, global: { stubs: { 'router-link': true } } })
  await flushPromises()
}
const $ = (sel) => wrapper.find(sel)

async function exportDays(from = '2026-11-04', to = '2026-11-05', { reopen = true } = {}) {
  // the panel stays open after an export, so a second run in one test must not click the opener again
  if (reopen) await $('[data-csv-open]').trigger('click')
  if (from) await $('[data-csv-from]').setValue(from)
  if (to) await $('[data-csv-to]').setValue(to)
  await $('[data-csv-run]').trigger('click')
  await flushPromises()
}

const rowsOf = (n, make) => Array.from({ length: n }, (_, i) => make(i + 1))
function serveQuery(all) {
  return (qs) => {
    const q = new URLSearchParams(qs)
    const page = Number(q.get('page') || 1)
    const size = Number(q.get('page_size') || 20)
    return { items: all.slice((page - 1) * size, page * size), total: all.length, page, page_size: size }
  }
}
const query = (fn, i = -1) => new URLSearchParams(fn.mock.calls.at(i)[0])

// the CSV cells of one exported row, by column title
function record(row = downloads[0].rows[0]) {
  return Object.fromEntries(downloads[0].columns.map((c) => [c.title, typeof c.get === 'function' ? c.get(row) : row[c.key]]))
}

// the page's own 开始 / 结束 filter
const pageFrom = () => wrapper.findAll('input[type="datetime-local"]')[0]
const pageTo = () => wrapper.findAll('input[type="datetime-local"]')[1]

describe('Usage', () => {
  const all = rowsOf(120, (i) => ({
    request_id: `r-${i}`, tenant_id: 7, tenant_name: 'Acme', token_prefix: 'abcd', model: 'gpt-x', channel_id: 3, channel_name: 'ch',
    prompt_tokens: 4, completion_tokens: 6, total_tokens: 10, latency_ms: 80, status_code: 200, usage_incomplete: false,
    owner_user_id: 0, created_at: '2026-11-04T08:00:00Z',
  }))
  beforeEach(() => {
    mocks.listUsage = vi.fn(async (qs) => serveQuery(all)(qs))
  })

  it('walks the usage list for the days with the page request filter', async () => {
    await mountPage(Usage, { hideSummary: true })
    await $('input[placeholder="精确匹配"]').setValue('r-5')
    await $('form.filter-board').trigger('submit')
    await flushPromises()
    mocks.listUsage.mockClear()

    await exportDays()
    expect(mocks.listUsage).toHaveBeenCalledTimes(2)
    for (const [i, call] of mocks.listUsage.mock.calls.entries()) {
      const q = new URLSearchParams(call[0])
      expect(q.get('page')).toBe(String(i + 1))
      expect(q.get('page_size')).toBe('100')
      expect(q.get('request_id')).toBe('r-5')
      expect(q.getAll('from')).toEqual([FROM])
      expect(q.getAll('to')).toEqual([TO])
    }
    expect(downloads[0].base).toBe('用量明细_2026-11-04至2026-11-05')
    expect(downloads[0].rows).toHaveLength(120)
  })

  it('writes the cells a customer reads', async () => {
    await mountPage(Usage, { hideSummary: true })
    await exportDays()
    expect(record()).toMatchObject({
      时间: dateTimeText('2026-11-04T08:00:00Z'),
      租户: 'Acme',
      持有人: '未分配',
      'API Key': 'sk-abcd…',
      模型: 'gpt-x',
      渠道: 'ch',
      '输入 tokens': 4,
      '输出 tokens': 6,
      '总 tokens': 10,
      'HTTP 状态': 200,
      用量不完整: false,
      request_id: 'r-1',
    })
  })

  it('with no panel days the page default window (the last 7 days) applies, and the table keeps 20 rows', async () => {
    await mountPage(Usage, { hideSummary: true })
    const pageQuery = query(mocks.listUsage)
    expect(pageQuery.get('page_size')).toBe('20')
    expect(pageQuery.get('from')).toBeTruthy()
    mocks.listUsage.mockClear()

    await exportDays('', '')
    const q = query(mocks.listUsage, 0)
    expect(q.get('from')).toBe(pageQuery.get('from'))
    expect(q.get('to')).toBe(pageQuery.get('to'))
    expect(q.get('page_size')).toBe('100')
    expect(downloads[0].base).toBe('用量明细')
  })

  it('a panel with only an end day drops the page start instead of mixing the two', async () => {
    await mountPage(Usage, { hideSummary: true })
    expect(query(mocks.listUsage).get('from')).toBeTruthy()
    mocks.listUsage.mockClear()
    await exportDays('', '2026-11-05')
    const q = query(mocks.listUsage, 0)
    expect(q.has('from')).toBe(false)
    expect(q.get('to')).toBe(TO)
  })
})

describe('Orders', () => {
  const all = rowsOf(130, (i) => ({
    order_no: `ORD${i}`, tenant_id: 7, tenant_name: 'Acme', order_type: 'new', total_amount: '12.50000000', currency: 'CNY', status: 'paid',
    created_at: '2026-11-04T08:00:00Z', paid_at: '2026-11-04T08:05:00Z', completed_at: '', closed_at: '',
    items: [{ sku_code: 'gpu-a', quantity: '2', unit_price: '6.25', amount: '12.5' }, { sku_code: 'net-b', quantity: '1', unit_price: '0', amount: '0' }],
    timeline: [],
  }))
  beforeEach(() => {
    mocks.listOrders = vi.fn(async (qs) => serveQuery(all)(qs))
  })

  it('pages explicitly (the page itself loads without page) with the days', async () => {
    await mountPage(Orders)
    expect(query(mocks.listOrders).has('page')).toBe(false)
    expect(query(mocks.listOrders).get('page_size')).toBe('50')
    mocks.listOrders.mockClear()

    await exportDays()
    expect(mocks.listOrders).toHaveBeenCalledTimes(2)
    for (const [i, call] of mocks.listOrders.mock.calls.entries()) {
      const q = new URLSearchParams(call[0])
      expect(q.get('page')).toBe(String(i + 1))
      expect(q.get('page_size')).toBe('100')
      expect(q.getAll('from')).toEqual([FROM])
      expect(q.getAll('to')).toEqual([TO])
    }
    expect(downloads[0].base).toBe('订单_2026-11-04至2026-11-05')
    expect(downloads[0].rows).toHaveLength(130)
  })

  it('writes one row per order with the exact amount and the line items joined', async () => {
    await mountPage(Orders)
    await exportDays()
    expect(record()).toMatchObject({
      订单号: 'ORD1',
      租户: 'Acme',
      商品: 'gpu-a + net-b',
      数量: 'gpu-a×2；net-b×1',
      状态: '已支付',
      金额: '12.50000000',
      币种: 'CNY',
      下单时间: dateTimeText('2026-11-04T08:00:00Z'),
      支付时间: dateTimeText('2026-11-04T08:05:00Z'),
      完成时间: '',
      关闭时间: '',
    })
  })

  it('uses the panel days over the page 开始 / 结束, and the page ones when the panel is empty', async () => {
    await mountPage(Orders)
    await pageFrom().setValue('2026-10-01T08:00')
    await pageTo().setValue('2026-10-02T08:00')
    await $('form.filter-board').trigger('submit')
    await flushPromises()
    const pageQuery = query(mocks.listOrders)
    mocks.listOrders.mockClear()

    await exportDays()
    let q = query(mocks.listOrders, 0)
    expect(q.getAll('from')).toEqual([FROM])
    expect(q.getAll('to')).toEqual([TO])

    mocks.listOrders.mockClear()
    await $('[data-csv-from]').setValue('')
    await $('[data-csv-to]').setValue('')
    await exportDays('', '', { reopen: false })
    q = query(mocks.listOrders, 0)
    expect(q.get('from')).toBe(pageQuery.get('from'))
    expect(q.get('to')).toBe(pageQuery.get('to'))
  })
})

describe('Recharges', () => {
  const all = rowsOf(210, (i) => ({
    recharge_no: `RCH${i}`, tenant_id: 7, tenant_name: 'Acme', amount: '100.00000000', currency: 'CNY', status: 'confirmed',
    created_at: '2026-11-04T08:00:00Z', confirmed_at: '2026-11-04T08:01:00Z', payment: { psp: 'wechat', payment_no: `PAY${i}` },
  }))
  beforeEach(() => {
    mocks.listRecharges = vi.fn(async (qs) => serveQuery(all)(qs))
  })

  it('walks the recharges for the days with the page status filter', async () => {
    await mountPage(Recharges)
    await $('form.filter-board select').setValue('confirmed')
    await $('form.filter-board').trigger('submit')
    await flushPromises()
    mocks.listRecharges.mockClear()

    await exportDays()
    expect(mocks.listRecharges).toHaveBeenCalledTimes(3)
    for (const [i, call] of mocks.listRecharges.mock.calls.entries()) {
      const q = new URLSearchParams(call[0])
      expect(q.get('page')).toBe(String(i + 1))
      expect(q.get('page_size')).toBe('100')
      expect(q.get('status')).toBe('confirmed')
      expect(q.getAll('from')).toEqual([FROM])
      expect(q.getAll('to')).toEqual([TO])
    }
    expect(downloads[0].base).toBe('充值记录_2026-11-04至2026-11-05')
    expect(downloads[0].rows).toHaveLength(210)
  })

  it('writes the exact amount, the channel and both times', async () => {
    await mountPage(Recharges)
    await exportDays()
    expect(record()).toMatchObject({
      充值单号: 'RCH1',
      租户: 'Acme',
      金额: '100.00000000',
      币种: 'CNY',
      状态: '已入账',
      创建时间: dateTimeText('2026-11-04T08:00:00Z'),
      入账时间: dateTimeText('2026-11-04T08:01:00Z'),
      支付单号: 'PAY1',
    })
    expect(record().渠道).not.toBe('')
    expect(record().渠道).not.toBe('—')
  })

  it('without days sends no window, and the page itself keeps page_size 50', async () => {
    await mountPage(Recharges)
    expect(query(mocks.listRecharges).get('page_size')).toBe('50')
    mocks.listRecharges.mockClear()
    await exportDays('', '')
    const q = query(mocks.listRecharges, 0)
    expect(q.has('from')).toBe(false)
    expect(q.has('to')).toBe(false)
    expect(downloads[0].base).toBe('充值记录')
  })
})

describe('BillingDetails (usage bill)', () => {
  const usage = [
    { request_id: 'q1', token_prefix: 'abcd', model: '=HYPERLINK("http://x")', created_at: '2026-11-04T08:00:00Z', prompt_tokens: 1, completion_tokens: 2, total_tokens: 3 },
  ]
  beforeEach(() => {
    mocks.listUsage = vi.fn(async () => ({ items: usage, total: 1 }))
    mocks.listLedger = vi.fn(async () => ({ items: [], total: 0 }))
    mocks.listTokens = vi.fn(async () => ({ items: [] }))
  })

  async function queryDays(from = '2026-11-04', to = '2026-11-05') {
    await $('input[aria-label="开始日期"]').setValue(from)
    await $('input[aria-label="结束日期"]').setValue(to)
    await $('form.bill-toolbar').trigger('submit')
    await flushPromises()
  }
  const exportButton = () => wrapper.findAll('button').find((b) => b.text() === '导出')

  it('queries the usage of the days up to the last millisecond of the end day, not the next midnight', async () => {
    await mountPage(BillingDetails)
    await queryDays('2026-11-04', '2026-11-05')
    const q = query(mocks.listUsage, 0)
    expect(q.get('from')).toBe(FROM)
    expect(q.get('to')).toBe(TO) // the usage list's `to` is inclusive: a row at exactly 11-06 00:00:00.000 is the 6th's
  })

  it('is disabled until something was queried', async () => {
    await mountPage(BillingDetails)
    expect(exportButton().attributes('disabled')).toBeDefined()
  })

  it('goes through the shared CSV writer and is named after the queried days', async () => {
    await mountPage(BillingDetails)
    await queryDays()
    expect(exportButton().attributes('disabled')).toBeUndefined()
    await exportButton().trigger('click')
    expect(downloads).toHaveLength(1)
    expect(downloads[0].base).toBe('用量明细_2026-11-04至2026-11-05')
    expect(downloads[0].columns.map((c) => c.title)).toEqual(expect.arrayContaining(['时间', '模型名称', '账单金额']))
    expect(downloads[0].rows).toHaveLength(1)
    // the formula-looking model name is handed over as it is; the shared writer neutralises it (csv-export.test.js)
    expect(record().模型名称).toBe('=HYPERLINK("http://x")')
  })

  it('the file name keeps the days that were queried when the date inputs are edited afterwards', async () => {
    await mountPage(BillingDetails)
    await queryDays('2026-11-04', '2026-11-05')
    await $('input[aria-label="开始日期"]').setValue('2026-01-01')
    await $('input[aria-label="结束日期"]').setValue('2026-01-31')
    await exportButton().trigger('click')
    expect(downloads[0].base).toBe('用量明细_2026-11-04至2026-11-05')
  })

  it('names the allocation view in the file', async () => {
    await mountPage(BillingDetails)
    await queryDays()
    const buttons = wrapper.findAll('.bill-viewbar .asset-tabs button')
    await buttons.find((b) => b.text() === '分摊').trigger('click')
    await $('select.bill-dim').setValue('key')
    await exportButton().trigger('click')
    expect(downloads[0].base).toBe('用量按密钥分摊_2026-11-04至2026-11-05')
  })
})
