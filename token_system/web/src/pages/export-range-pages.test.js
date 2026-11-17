import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))
vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }) }))

const downloads = []
vi.mock('../csv-export', () => ({
  downloadCSV: (base, columns, rows) => downloads.push({ base, columns, rows }),
}))

import { applyIdentity, clearSession } from '../auth'
import Tenants from './Tenants.vue'
import ReconTickets from './ReconTickets.vue'
import Audit from './Audit.vue'
import Metering from './Metering.vue'
import Provisioning from './Provisioning.vue'
import Resources from './Resources.vue'

// The CSV export panel on seven pages. Each page's export must send the chosen
// days to ITS list endpoint (as RFC 3339, end day included) together with the
// filters that page has, page the answer 100 rows at a time, and put every row
// of every page into the file, with the date in the file name.
const local = (y, m, d) => new Date(y, m - 1, d, 0, 0, 0)
const FROM = local(2026, 11, 4).toISOString()
const TO = local(2026, 11, 6).toISOString() // the end date 11-05 is included, `to` is exclusive

let wrapper
beforeEach(() => {
  downloads.length = 0
  for (const k of Object.keys(mocks)) delete mocks[k]
  applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: ['tenant.read', 'iam.read', 'audit.read', 'provisioning.read', 'bill.write', 'channel.read'], data_scope: { type: 'platform' } })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  clearSession()
})

async function mountPage(Page) {
  wrapper = mount(Page, { attachTo: document.body, global: { stubs: { 'router-link': true } } })
  await flushPromises()
}
const $ = (sel) => wrapper.find(sel)

async function exportDays(from = '2026-11-04', to = '2026-11-05') {
  await $('[data-csv-open]').trigger('click')
  if (from) await $('[data-csv-from]').setValue(from)
  if (to) await $('[data-csv-to]').setValue(to)
  await $('[data-csv-run]').trigger('click')
  await flushPromises()
}

// n rows served page by page like the paged backends
const rowsOf = (n, make) => Array.from({ length: n }, (_, i) => make(i + 1))
function serveObject(all) {
  return (p) => {
    const size = p.page_size || 20
    const start = ((p.page || 1) - 1) * size
    return { items: all.slice(start, start + size), total: all.length, page: p.page, page_size: size }
  }
}
function serveQuery(all) {
  return (qs) => serveObject(all)(Object.fromEntries(new URLSearchParams(qs)) && {
    page: Number(new URLSearchParams(qs).get('page') || 1),
    page_size: Number(new URLSearchParams(qs).get('page_size') || 20),
  })
}
const query = (fn, i = -1) => new URLSearchParams(fn.mock.calls.at(i)[0])

describe('Tenants', () => {
  it('walks the tenant list for the days and exports all of it', async () => {
    const all = rowsOf(230, (i) => ({ id: i, name: `t-${i}`, status: 'active', billing_cycle: 'monthly', metering_window: 'hourly', settlement_currency: 'CNY', created_at: '2026-11-04T08:00:00Z' }))
    mocks.listTenants = vi.fn(async (p) => serveObject(all)(p))
    await mountPage(Tenants)
    mocks.listTenants.mockClear()

    await exportDays()
    const calls = mocks.listTenants.mock.calls.map((c) => c[0])
    expect(calls.map((c) => c.page)).toEqual([1, 2, 3])
    expect(calls.every((c) => c.page_size === 100 && c.from === FROM && c.to === TO)).toBe(true)
    expect(downloads).toHaveLength(1)
    expect(downloads[0].base).toBe('租户_2026-11-04至2026-11-05')
    expect(downloads[0].rows).toHaveLength(230)
    expect(downloads[0].columns.map((c) => c.title)).toContain('创建时间')
  })

  it('keeps the search the table has', async () => {
    mocks.listTenants = vi.fn(async (p) => serveObject([{ id: 1, name: 'acme' }])(p))
    await mountPage(Tenants)
    await $('[data-dt-search]').setValue('acme')
    await $('form.dt-search').trigger('submit')
    await flushPromises()
    mocks.listTenants.mockClear()
    await exportDays()
    expect(mocks.listTenants.mock.calls[0][0]).toMatchObject({ q: 'acme', page: 1, page_size: 100, from: FROM, to: TO })
  })

  it('does not disturb the table it sits on', async () => {
    const all = rowsOf(230, (i) => ({ id: i, name: `t-${i}`, status: 'active' }))
    mocks.listTenants = vi.fn(async (p) => serveObject(all)(p))
    await mountPage(Tenants)
    const shown = wrapper.findAll('[data-dt-row]').length
    await exportDays()
    expect(wrapper.findAll('[data-dt-row]')).toHaveLength(shown)
    expect(wrapper.find('[data-dt-pages]').text()).toBe('12')
  })
})

describe('ReconTickets', () => {
  it('exports the window under the status filter of the page', async () => {
    const all = rowsOf(150, (i) => ({ ticket_no: `T-${i}`, bill_no: `B-${i}`, tenant_id: 1, status: 'open', amount_gap: '1', token_gap: 0, funds_gap: '0', created_at: '2026-11-04T08:00:00Z' }))
    mocks.listReconTickets = vi.fn(async (p) => serveObject(all)(p))
    await mountPage(ReconTickets)
    mocks.listReconTickets.mockClear()

    await exportDays()
    const calls = mocks.listReconTickets.mock.calls.map((c) => c[0])
    expect(calls.map((c) => c.page)).toEqual([1, 2])
    expect(calls[0]).toMatchObject({ status: 'open', page_size: 100, from: FROM, to: TO })
    expect(downloads[0].base).toBe('对账工单_2026-11-04至2026-11-05')
    expect(downloads[0].rows).toHaveLength(150)
    expect(downloads[0].columns.map((c) => c.title)).toContain('创建时间')
  })

  it('follows the status select', async () => {
    mocks.listReconTickets = vi.fn(async (p) => serveObject([])(p))
    await mountPage(ReconTickets)
    await $('[data-filter-status]').setValue('closed')
    mocks.listReconTickets.mockClear()
    await exportDays()
    expect(mocks.listReconTickets.mock.calls[0][0].status).toBe('closed')
  })
})

describe('Audit', () => {
  beforeEach(() => {
    mocks.listUsers = vi.fn(async () => ({ items: [] }))
  })

  it('sends the window with the operator filter and pages 100 at a time', async () => {
    const all = rowsOf(205, (i) => ({ id: i, actor_user_id: 5, actor_name: 'ops', action: 'tenant.update', target_type: 'tenant', target_id: String(i), result: 'ok', created_at: '2026-11-04 10:00:00' }))
    mocks.listAudit = vi.fn(async (qs) => serveQuery(all)(qs))
    await mountPage(Audit)
    await $('input[placeholder="用户 ID"]').setValue('5')
    mocks.listAudit.mockClear()

    await exportDays()
    expect(mocks.listAudit).toHaveBeenCalledTimes(3)
    for (const [i, call] of mocks.listAudit.mock.calls.entries()) {
      const q = new URLSearchParams(call[0])
      expect(q.get('page')).toBe(String(i + 1))
      expect(q.get('page_size')).toBe('100')
      expect(q.get('actor_user_id')).toBe('5')
      expect(q.get('from')).toBe(FROM)
      expect(q.get('to')).toBe(TO)
    }
    expect(downloads[0].base).toBe('审计_2026-11-04至2026-11-05')
    expect(downloads[0].rows).toHaveLength(205)
  })

  it('without days sends no window', async () => {
    mocks.listAudit = vi.fn(async (qs) => serveQuery([{ id: 1 }])(qs))
    await mountPage(Audit)
    mocks.listAudit.mockClear()
    await exportDays('', '')
    const q = query(mocks.listAudit)
    expect(q.has('from')).toBe(false)
    expect(q.has('to')).toBe(false)
    expect(downloads[0].base).toBe('审计')
  })

  it('the page itself still loads 20 rows without a window', async () => {
    mocks.listAudit = vi.fn(async (qs) => serveQuery([])(qs))
    await mountPage(Audit)
    const q = query(mocks.listAudit)
    expect(q.get('page_size')).toBe('20')
    expect(q.has('from')).toBe(false)
  })
})

describe('Metering', () => {
  beforeEach(() => {
    mocks.listTenants = vi.fn(async () => ({ items: [] }))
    mocks.listChannels = vi.fn(async () => ({ items: [] }))
  })
  const all = rowsOf(120, (i) => ({ id: i, tenant_id: 1, tenant_name: 'Acme', model: 'm', channel_id: 0, request_count: 1, total_tokens: 2, period_start: '2026-11-04T00:00:00Z', period_end: '2026-11-04T01:00:00Z' }))

  it('uses the days of the panel over the page time filter, and keeps the page model filter', async () => {
    mocks.listMeteringRecords = vi.fn(async (qs) => serveQuery(all)(qs))
    await mountPage(Metering)
    await $('input[placeholder="全部"]').setValue('gpt-4')
    mocks.listMeteringRecords.mockClear()

    await exportDays()
    expect(mocks.listMeteringRecords).toHaveBeenCalledTimes(2)
    for (const call of mocks.listMeteringRecords.mock.calls) {
      const q = new URLSearchParams(call[0])
      expect(q.get('model')).toBe('gpt-4')
      expect(q.get('page_size')).toBe('100')
      expect(q.getAll('from')).toEqual([FROM]) // the panel's, not also the page's
      expect(q.getAll('to')).toEqual([TO])
    }
    expect(downloads[0].base).toBe('计量_2026-11-04至2026-11-05')
    expect(downloads[0].rows).toHaveLength(120)
  })

  it('with no days in the panel the page own 开始 / 结束 filter applies', async () => {
    mocks.listMeteringRecords = vi.fn(async (qs) => serveQuery(all)(qs))
    await mountPage(Metering)
    const pageQuery = query(mocks.listMeteringRecords)
    expect(pageQuery.get('from')).toBeTruthy()
    mocks.listMeteringRecords.mockClear()

    await exportDays('', '')
    const q = query(mocks.listMeteringRecords, 0)
    expect(q.get('from')).toBe(pageQuery.get('from'))
    expect(q.get('to')).toBe(pageQuery.get('to'))
    expect(q.get('page_size')).toBe('100')
    expect(downloads[0].base).toBe('计量')
  })

  it('a panel with only a start day drops the page end filter instead of mixing the two', async () => {
    mocks.listMeteringRecords = vi.fn(async (qs) => serveQuery(all)(qs))
    await mountPage(Metering)
    expect(query(mocks.listMeteringRecords).get('to')).toBeTruthy() // the page has an end
    mocks.listMeteringRecords.mockClear()
    await exportDays('2026-11-04', '')
    const q = query(mocks.listMeteringRecords, 0)
    expect(q.get('from')).toBe(FROM)
    expect(q.has('to')).toBe(false)
  })

  it('the table keeps page_size 20', async () => {
    mocks.listMeteringRecords = vi.fn(async (qs) => serveQuery(all)(qs))
    await mountPage(Metering)
    expect(query(mocks.listMeteringRecords).get('page_size')).toBe('20')
  })
})

describe('Provisioning', () => {
  const jobs = rowsOf(130, (i) => ({
    provisioning_id: `PRV${i}`, order_id: `ORD${i}`, tenant_id: 9, status: 'FAILED', retry_count: 0, rollback_reason: '', plan: [], instances: [],
    started_at: '', finished_at: '', created_at: '2026-11-04T09:00:00Z', updated_at: '2026-11-04T09:00:00Z',
  }))
  beforeEach(() => {
    mocks.listProvisioning = vi.fn(async (qs) => serveQuery(jobs)(qs))
    mocks.provisioningStats = vi.fn(async () => ({ total: 130, by_status: { FAILED: 130 } }))
    mocks.listTenants = vi.fn(async () => ({ items: [{ id: 9, name: 'Acme' }] }))
  })

  it('keeps the applied status filter and replaces the page dates with the panel dates', async () => {
    await mountPage(Provisioning)
    await $('[data-status-chip="FAILED"]').trigger('click')
    await $('[data-filter-from]').setValue('2026-01-01')
    await $('[data-filter-to]').setValue('2026-01-31')
    await $('[data-apply]').trigger('click')
    await flushPromises()
    mocks.listProvisioning.mockClear()

    await exportDays()
    expect(mocks.listProvisioning).toHaveBeenCalledTimes(2)
    for (const call of mocks.listProvisioning.mock.calls) {
      const q = new URLSearchParams(call[0])
      expect(q.get('status')).toBe('FAILED')
      expect(q.get('page_size')).toBe('100')
      expect(q.getAll('from')).toEqual([FROM])
      expect(q.getAll('to')).toEqual([TO])
    }
    expect(downloads[0].base).toBe('开通任务_2026-11-04至2026-11-05')
    expect(downloads[0].rows).toHaveLength(130)
    expect(downloads[0].columns.map((c) => c.title)).toContain('创建时间')
  })

  it('without panel dates the page own 创建于 dates apply', async () => {
    await mountPage(Provisioning)
    await $('[data-filter-from]').setValue('2026-01-01')
    await $('[data-filter-to]').setValue('2026-01-31')
    await $('[data-apply]').trigger('click')
    await flushPromises()
    mocks.listProvisioning.mockClear()

    await exportDays('', '')
    const q = query(mocks.listProvisioning, 0)
    expect(q.get('from')).toBe(local(2026, 1, 1).toISOString())
    expect(q.get('to')).toBe(local(2026, 2, 1).toISOString())
  })

  it('a panel with only an end day drops the page start filter instead of mixing the two', async () => {
    await mountPage(Provisioning)
    await $('[data-filter-from]').setValue('2026-01-01')
    await $('[data-apply]').trigger('click')
    await flushPromises()
    expect(query(mocks.listProvisioning).get('from')).toBeTruthy()
    mocks.listProvisioning.mockClear()
    await exportDays('', '2026-11-05')
    const q = query(mocks.listProvisioning, 0)
    expect(q.has('from')).toBe(false)
    expect(q.get('to')).toBe(TO)
  })

  it('exports the filter that is applied, not one only typed into the form', async () => {
    await mountPage(Provisioning)
    await $('[data-status-chip="ACTIVE"]').trigger('click') // typed, not applied
    mocks.listProvisioning.mockClear()
    await exportDays()
    expect(query(mocks.listProvisioning, 0).has('status')).toBe(false)
  })
})

describe('Resources', () => {
  const items = rowsOf(250, (i) => ({ instance_id: `ri-${i}`, resource_type: 'token', sku_name: 'S', sku_code: 'sku', status: 'RUNNING', provisioning_id: 'p', bindings: [], created_at: '2026-11-04T09:00:00Z' }))
  it('pages explicitly (the page itself loads without page) with the type, status and days', async () => {
    mocks.listResources = vi.fn(async (qs) => {
      const q = new URLSearchParams(qs)
      if (!q.has('page')) return { items: items.slice(0, 50), total: 250, page: 1, page_size: 50 }
      return serveQuery(items)(qs)
    })
    await mountPage(Resources)
    expect(new URLSearchParams(mocks.listResources.mock.calls[0][0]).has('page')).toBe(false)
    mocks.listResources.mockClear()

    await exportDays()
    expect(mocks.listResources).toHaveBeenCalledTimes(3)
    for (const [i, call] of mocks.listResources.mock.calls.entries()) {
      const q = new URLSearchParams(call[0])
      expect(q.get('page')).toBe(String(i + 1))
      expect(q.get('page_size')).toBe('100')
      expect(q.get('status')).toBe('RUNNING') // the page default
      expect(q.get('from')).toBe(FROM)
      expect(q.get('to')).toBe(TO)
    }
    expect(downloads[0].base).toBe('资源_2026-11-04至2026-11-05')
    expect(downloads[0].rows).toHaveLength(250)
    expect(downloads[0].columns.map((c) => c.title)).toContain('创建时间')
  })

  it('follows the status select of the page', async () => {
    mocks.listResources = vi.fn(async (qs) => (new URLSearchParams(qs).has('page') ? serveQuery([])(qs) : { items: [] }))
    await mountPage(Resources)
    await wrapper.findAll('select')[1].setValue('')
    mocks.listResources.mockClear()
    await exportDays()
    const exportCall = mocks.listResources.mock.calls.find((c) => new URLSearchParams(c[0]).has('page'))
    expect(new URLSearchParams(exportCall[0]).has('status')).toBe(false)
  })
})
