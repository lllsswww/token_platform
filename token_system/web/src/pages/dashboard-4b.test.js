import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))

import { applyIdentity, clearSession } from '../auth'
import AdminDashboard from './AdminDashboard.vue'
import PortalDashboard from './PortalDashboard.vue'

const Blank = { render: () => null }
const router = createRouter({
  history: createMemoryHistory(),
  routes: [{ path: '/', component: Blank }, { path: '/:rest(.*)', component: Blank }],
})

let wrapper
function platform(caps) {
  applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: caps, data_scope: { type: 'platform' } })
}
function tenant(caps) {
  applyIdentity({ user: { id: 2, name: 'cust' }, capabilities: caps, data_scope: { type: 'tenant', tenant_id: 7 } })
}
async function mountPage(Page) {
  await router.push('/')
  wrapper = mount(Page, { attachTo: document.body, global: { plugins: [router] } })
  await flushPromises()
}

function deferred() {
  let resolve
  let reject
  const promise = new Promise((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

// 7 local days ending today; 5000 requests in total, far more than one page of detail rows.
function dayBuckets(n = 7, per = 700) {
  return Array.from({ length: n }, (_, i) => ({
    key: `2026-11-${String(7 + i).padStart(2, '0')}`,
    label: `11/${7 + i}`,
    requests: per,
    prompt_tokens: 600,
    completion_tokens: 400,
    total_tokens: 1000,
  }))
}
function summary(group, q = {}) {
  if (group === 'model') {
    return {
      group, items: [{ key: 'gpt-a', label: 'gpt-a', total_tokens: 3000 }, { key: 'gpt-b', label: 'gpt-b', total_tokens: 1000 }],
      others: { key: 'others', label: '其他', total_tokens: 500 },
      totals: { requests: 5000, total_tokens: 4500 },
    }
  }
  if (group === 'tenant') {
    return {
      group, items: [{ key: '7', tenant_id: 7, label: 'Acme', total_tokens: 4000 }],
      totals: { requests: 5000, total_tokens: 4000 },
    }
  }
  const n = group === 'hour' ? 24 : q.days || 7
  return {
    group, items: dayBuckets(n),
    totals: { requests: 5000, prompt_tokens: 3600, completion_tokens: 2400, total_tokens: 6000 },
  }
}

const healthy = () => ({ mysql_ok: true, redis_ok: true, kafka_ok: true, kafka_configured: true, error_rate: 0, requests: 10, p99_ms: 10, qps: 1, capacity_alert_pct: 90 })

beforeEach(() => {
  for (const k of Object.keys(mocks)) delete mocks[k]
  mocks.health = vi.fn(async () => healthy())
  mocks.listAlerts = vi.fn(async () => ({ items: [], total: 0, todos: [] }))
  mocks.listTenants = vi.fn(async () => ({ items: [{ id: 7, name: 'Acme', status: 'active' }] }))
  mocks.listChannels = vi.fn(async () => ({ items: [] }))
  mocks.listAudit = vi.fn(async () => ({ items: [{ id: 1, action: 'x.y', actor_name: 'ops', created_at: '2026-11-13T01:00:00Z' }] }))
  mocks.listBills = vi.fn(async () => ({ items: [], total: 0 }))
  mocks.listComputePools = vi.fn(async () => ({ items: [] }))
  mocks.listUsage = vi.fn(async () => ({ items: [], total: 4321 }))
  mocks.usageSummary = vi.fn(async (qs) => {
    const q = new URLSearchParams(qs)
    return summary(q.get('group'))
  })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  clearSession()
})

const ALL = ['usage.read', 'health.read', 'alert.read', 'tenant.read', 'channel.read', 'audit.read']
const panel = (name) => wrapper.find(`[data-panel="${name}"]`)
const groups = () => mocks.usageSummary.mock.calls.map((c) => new URLSearchParams(c[0]).get('group'))

describe('AdminDashboard usage panels read the server aggregate', () => {
  it('asks /usage/summary for day, model and tenant, and no longer downloads detail rows', async () => {
    platform(ALL)
    await mountPage(AdminDashboard)
    expect(groups().sort()).toEqual(['day', 'model', 'tenant'])
    // the only detail call left is the count for "本月请求" (one row per page)
    expect(mocks.listUsage).toHaveBeenCalledTimes(1)
    expect(new URLSearchParams(mocks.listUsage.mock.calls[0][0]).get('page_size')).toBe('1')
    for (const c of mocks.usageSummary.mock.calls) {
      const q = new URLSearchParams(c[0])
      expect(q.get('from')).toBeTruthy()
      expect(q.get('to')).toBeTruthy()
      expect(q.get('tz_offset')).toBe(String(-new Date().getTimezoneOffset()))
    }
  })

  it('still loads the tenant KPI without a page parameter and counts every row', async () => {
    platform(ALL)
    mocks.listTenants = vi.fn(async () => ({
      items: [
        { id: 1, name: 'A', status: 'active' },
        { id: 2, name: 'B', status: 'active' },
        { id: 3, name: 'C', status: 'suspended' },
      ],
    }))
    await mountPage(AdminDashboard)
    expect(mocks.listTenants).toHaveBeenCalledTimes(1)
    expect(mocks.listTenants.mock.calls[0]).toEqual([])
    expect(wrapper.text()).toContain('停用 1')
  })

  it('draws every bucket the server returned and states the real total', async () => {
    platform(ALL)
    await mountPage(AdminDashboard)
    const day = panel('usage-day')
    expect(day.findAll('.bar-col')).toHaveLength(7)
    const note = day.find('[data-usage-note]').text()
    expect(note).toContain('5,000')
    expect(note).not.toContain('偏低')
    expect(day.text()).toContain('输入 3,600')
    expect(day.text()).toContain('输出 2,400')
    // rankings come from the server, with the remainder as a last row
    expect(panel('usage-model').text()).toContain('gpt-a')
    expect(panel('usage-model').text()).toContain('其他')
    expect(panel('usage-tenant').text()).toContain('Acme')
  })

  it('shows skeletons while loading and replaces them with content', async () => {
    platform(ALL)
    const d = deferred()
    mocks.usageSummary = vi.fn(() => d.promise)
    await router.push('/')
    wrapper = mount(AdminDashboard, { attachTo: document.body, global: { plugins: [router] } })
    await flushPromises()
    expect(panel('usage-day').find('[data-panel-loading]').exists()).toBe(true)
    expect(panel('usage-model').find('[data-panel-loading]').exists()).toBe(true)
    d.resolve(summary('day'))
    await flushPromises()
    expect(panel('usage-day').find('[data-panel-loading]').exists()).toBe(false)
  })
})

describe('AdminDashboard panels fail and retry on their own', () => {
  it('one failing panel does not hide the others and there is no combined banner', async () => {
    platform(ALL)
    mocks.usageSummary = vi.fn(async (qs) => {
      const g = new URLSearchParams(qs).get('group')
      if (g === 'model') throw new Error('model query broke')
      return summary(g)
    })
    mocks.listAudit = vi.fn(async () => { throw new Error('audit down') })
    await mountPage(AdminDashboard)

    expect(panel('usage-model').find('[data-panel-error]').text()).toContain('model query broke')
    expect(panel('audit').find('[data-panel-error]').text()).toContain('audit down')
    // everything else rendered normally
    expect(panel('usage-day').findAll('.bar-col')).toHaveLength(7)
    expect(panel('usage-day').find('[data-panel-error]').exists()).toBe(false)
    expect(panel('usage-tenant').text()).toContain('Acme')
    expect(panel('channels').find('[data-panel-error]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('部分数据没有加载')
  })

  it('retrying reloads only that panel', async () => {
    platform(ALL)
    let broken = true
    mocks.usageSummary = vi.fn(async (qs) => {
      const g = new URLSearchParams(qs).get('group')
      if (g === 'model' && broken) throw new Error('model query broke')
      return summary(g)
    })
    await mountPage(AdminDashboard)
    const before = mocks.usageSummary.mock.calls.length
    const auditCalls = mocks.listAudit.mock.calls.length
    broken = false
    await panel('usage-model').find('[data-panel-retry]').trigger('click')
    await flushPromises()
    expect(mocks.usageSummary.mock.calls.length).toBe(before + 1)
    expect(groups().at(-1)).toBe('model')
    expect(mocks.listAudit.mock.calls.length).toBe(auditCalls)
    expect(panel('usage-model').find('[data-panel-error]').exists()).toBe(false)
    expect(panel('usage-model').text()).toContain('gpt-a')
  })

  it('a failed KPI source shows a retry on its own card only', async () => {
    platform(ALL)
    mocks.listTenants = vi.fn(async () => { throw new Error('tenants down') })
    await mountPage(AdminDashboard)
    const failed = wrapper.find('[data-kpi="活跃租户"]')
    expect(failed.text()).toContain('活跃租户没有加载')
    expect(failed.find('[data-panel-retry]').exists()).toBe(true)
    expect(wrapper.find('[data-kpi="告警"]').find('[data-panel-retry]').exists()).toBe(false)
    expect(wrapper.find('[data-kpi="本月请求"]').text()).toContain('4,321')

    mocks.listTenants = vi.fn(async () => ({ items: [{ id: 7, name: 'Acme', status: 'active' }] }))
    await failed.find('[data-panel-retry]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-kpi="活跃租户"]').text()).toContain('1')
    expect(wrapper.find('[data-kpi="活跃租户"]').find('[data-panel-retry]').exists()).toBe(false)
  })

  it('a failing health or alert source is reported next to the todos, with a retry', async () => {
    platform(ALL)
    mocks.listAlerts = vi.fn(async () => { throw new Error('alerts down') })
    await mountPage(AdminDashboard)
    const ops = panel('ops')
    expect(ops.find('[data-panel-error]').text()).toContain('告警没有加载')
    // "nothing to do" must not be claimed while a source is unknown
    expect(ops.find('[data-todos]').text()).not.toContain('没有需要立刻处理')
    mocks.listAlerts = vi.fn(async () => ({ items: [], total: 0, todos: [] }))
    await ops.find('[data-panel-retry]').trigger('click')
    await flushPromises()
    expect(ops.find('[data-panel-error]').exists()).toBe(false)
    expect(ops.find('[data-todos]').text()).toContain('没有需要立刻处理')
  })

  it('a failed refresh keeps the numbers that were already on screen', async () => {
    platform(ALL)
    await mountPage(AdminDashboard)
    mocks.usageSummary = vi.fn(async () => { throw new Error('now down') })
    await wrapper.find('.dash-head-side button').trigger('click')
    await flushPromises()
    const day = panel('usage-day')
    expect(day.find('[data-panel-error]').exists()).toBe(true)
    expect(day.findAll('.bar-col')).toHaveLength(7)
  })
})

describe('AdminDashboard time range', () => {
  it('offers 24 hours, 7 days and 30 days, with 7 days selected', async () => {
    platform(ALL)
    await mountPage(AdminDashboard)
    const buttons = panel('usage-day').findAll('[data-range]')
    expect(buttons.map((b) => b.attributes('data-range'))).toEqual(['24h', '7d', '30d'])
    expect(buttons.find((b) => b.attributes('aria-pressed') === 'true').attributes('data-range')).toBe('7d')
    expect(panel('usage-day').find('h2').text()).toContain('近 7 日')
  })

  it('switching reloads all three usage panels for the new window', async () => {
    platform(ALL)
    await mountPage(AdminDashboard)
    mocks.usageSummary.mockClear()
    await panel('usage-day').find('[data-range="24h"]').trigger('click')
    await flushPromises()
    expect(mocks.usageSummary).toHaveBeenCalledTimes(3)
    const byGroup = Object.fromEntries(mocks.usageSummary.mock.calls.map((c) => {
      const q = new URLSearchParams(c[0])
      return [q.get('group'), q]
    }))
    expect(Object.keys(byGroup).sort()).toEqual(['hour', 'model', 'tenant'])
    const span = new Date(byGroup.hour.get('to')) - new Date(byGroup.hour.get('from'))
    expect(span).toBeLessThanOrEqual(24 * 3600 * 1000)
    expect(span).toBeGreaterThan(23 * 3600 * 1000)
    // the rankings cover the same window as the chart
    expect(byGroup.model.get('from')).toBe(byGroup.hour.get('from'))
    expect(panel('usage-day').find('h2').text()).toContain('近 24 小时')
    expect(panel('usage-day').findAll('.bar-col')).toHaveLength(24)

    mocks.usageSummary.mockClear()
    await panel('usage-day').find('[data-range="30d"]').trigger('click')
    await flushPromises()
    const g = mocks.usageSummary.mock.calls.map((c) => new URLSearchParams(c[0]).get('group')).sort()
    expect(g).toEqual(['day', 'model', 'tenant'])
  })

  it('does not show the old range\'s numbers under the new title while waiting', async () => {
    platform(ALL)
    await mountPage(AdminDashboard)
    const d = deferred()
    mocks.usageSummary = vi.fn(() => d.promise)
    await panel('usage-day').find('[data-range="30d"]').trigger('click')
    await flushPromises()
    expect(panel('usage-day').find('[data-panel-loading]').exists()).toBe(true)
    expect(panel('usage-day').findAll('.bar-col')).toHaveLength(0)
    d.resolve(summary('day', { days: 30 }))
    await flushPromises()
    expect(panel('usage-day').findAll('.bar-col')).toHaveLength(30)
  })

  it('an answer for the range the user already left is dropped', async () => {
    platform(ALL)
    await mountPage(AdminDashboard)
    const slow = deferred()
    const calls = []
    mocks.usageSummary = vi.fn((qs) => {
      const q = new URLSearchParams(qs)
      const g = q.get('group')
      calls.push(g)
      // the first 24h request (the hour chart) hangs; everything after answers
      if (g === 'hour' && calls.filter((x) => x === 'hour').length === 1) return slow.promise
      return Promise.resolve(summary(g))
    })
    await panel('usage-day').find('[data-range="24h"]').trigger('click')
    await flushPromises()
    await panel('usage-day').find('[data-range="30d"]').trigger('click')
    await flushPromises()
    expect(panel('usage-day').findAll('.bar-col')).toHaveLength(7)
    slow.resolve(summary('hour'))
    await flushPromises()
    expect(panel('usage-day').findAll('.bar-col')).toHaveLength(7)
    expect(panel('usage-day').find('h2').text()).toContain('近 30 日')
  })
})

describe('AdminDashboard without usage.read', () => {
  it('does not call the usage endpoints at all', async () => {
    platform(['health.read'])
    await mountPage(AdminDashboard)
    expect(mocks.usageSummary).not.toHaveBeenCalled()
    expect(mocks.listUsage).not.toHaveBeenCalled()
    expect(panel('usage-day').exists()).toBe(false)
  })
})

describe('PortalDashboard usage panels', () => {
  const caps = ['usage.read']
  beforeEach(() => {
    mocks.listAccounts = vi.fn(async () => ({ items: [] }))
    mocks.listMyInvites = vi.fn(async () => ({ items: [] }))
    mocks.listUsage = vi.fn(async () => ({ items: [], total: 12 }))
  })

  it('reads the aggregate for its own tenant instead of the last 100 detail rows', async () => {
    tenant(caps)
    await mountPage(PortalDashboard)
    expect(groups().sort()).toEqual(['day', 'model'])
    expect(mocks.listUsage).toHaveBeenCalledTimes(1) // month count only
    expect(new URLSearchParams(mocks.listUsage.mock.calls[0][0]).get('page_size')).toBe('1')
    const day = panel('usage-day')
    expect(day.findAll('.bar-col')).toHaveLength(7)
    expect(day.find('[data-usage-note]').text()).toContain('5,000')
    expect(panel('usage-model').text()).toContain('gpt-a')
  })

  it('a failing usage panel has its own retry and leaves the other panel alone', async () => {
    tenant(caps)
    let broken = true
    mocks.usageSummary = vi.fn(async (qs) => {
      const g = new URLSearchParams(qs).get('group')
      if (g === 'model' && broken) throw new Error('nope')
      return summary(g)
    })
    await mountPage(PortalDashboard)
    expect(panel('usage-model').find('[data-panel-error]').exists()).toBe(true)
    expect(panel('usage-day').findAll('.bar-col')).toHaveLength(7)
    broken = false
    await panel('usage-model').find('[data-panel-retry]').trigger('click')
    await flushPromises()
    expect(panel('usage-model').text()).toContain('gpt-a')
  })

  it('switching the range reloads both usage panels', async () => {
    tenant(caps)
    await mountPage(PortalDashboard)
    mocks.usageSummary.mockClear()
    await panel('usage-day').find('[data-range="30d"]').trigger('click')
    await flushPromises()
    expect(groups().sort()).toEqual(['day', 'model'])
    expect(panel('usage-day').find('h2').text()).toContain('近 30 日')
  })
})
