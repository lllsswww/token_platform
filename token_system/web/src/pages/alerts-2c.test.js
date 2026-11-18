import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))

import { applyIdentity, clearSession } from '../auth'
import { settleConfirm } from '../composables/useConfirm'
import AdminDashboard from './AdminDashboard.vue'
import Alerts from './Alerts.vue'

const Blank = { render: () => null }
const router = createRouter({
  history: createMemoryHistory(),
  routes: [
    { path: '/', component: Blank },
    { path: '/alerts', component: Blank, meta: { caps: ['alert.read'] } },
    { path: '/health', component: Blank, meta: { caps: ['health.read'] } },
    { path: '/provisioning', component: Blank, meta: { caps: ['provisioning.read'] } },
    { path: '/compute/pools', component: Blank, meta: { caps: ['compute.pool.read'] } },
    { path: '/kyc-review', component: Blank, meta: { caps: ['kyc.read'] } },
    { path: '/billing-details', component: Blank, meta: { caps: ['bill.read'] } },
  ],
})

let wrapper
function platform(caps) {
  applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: caps, data_scope: { type: 'platform' } })
}
async function mountPage(Page) {
  await router.push('/')
  wrapper = mount(Page, { attachTo: document.body, global: { plugins: [router] } })
  await flushPromises()
}

const feed = () => ({
  items: [
    {
      id: 'provisioning:stuck', severity: 'red', source: 'resource', title: '开通卡住',
      detail: '2 个任务超过 15m 未结束', link: '/provisioning', runbook: '查看任务详情后重试', since: '2026-11-13T08:00:00Z',
    },
    {
      id: 'kyc:backlog', severity: 'yellow', source: 'resource', title: '实名积压',
      detail: '3 份待审', link: '/kyc-review', since: '2026-11-13T08:01:00Z',
    },
    {
      id: 'mysql:down', severity: 'red', source: 'controlplane', title: 'MySQL 不可用',
      detail: 'ping failed', link: '/health', runbook: '检查连接', since: '2026-11-13T08:02:00Z',
    },
  ],
  total: 3,
  todos: [
    { id: 'todo:provisioning', text: '2 个开通失败', link: '/provisioning', severity: 'red' },
    { id: 'todo:kyc', text: '3 份实名待审', link: '/kyc-review', severity: 'yellow' },
  ],
})

beforeEach(() => {
  for (const k of Object.keys(mocks)) delete mocks[k]
  mocks.listAlerts = vi.fn(async () => feed())
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = null
  clearSession()
})

describe('Alerts page', () => {
  it('shows runbook and a clickable link for each alert', async () => {
    platform(['alert.read', 'provisioning.read', 'kyc.read', 'health.read'])
    await mountPage(Alerts)
    const rows = wrapper.findAll('[data-alert]')
    expect(rows).toHaveLength(3)
    expect(rows[0].find('[data-runbook]').text()).toContain('查看任务详情后重试')
    expect(rows[1].find('[data-runbook]').exists()).toBe(false) // no runbook, no empty line
    const link = rows[0].find('a[data-link]')
    expect(link.exists()).toBe(true)
    expect(link.attributes('href')).toBe('/provisioning')
    expect(rows[2].find('a[data-link]').attributes('href')).toBe('/health')
  })

  it('shows the link as plain text when the user lacks the capability', async () => {
    platform(['alert.read', 'health.read'])
    await mountPage(Alerts)
    const rows = wrapper.findAll('[data-alert]')
    expect(rows[0].find('a[data-link]').exists()).toBe(false)
    expect(rows[0].find('[data-link-denied]').text()).toBe('/provisioning')
    expect(rows[2].find('a[data-link]').exists()).toBe(true)
  })

  it('filters by severity and by source, and reports no match', async () => {
    platform(['alert.read'])
    await mountPage(Alerts)
    await wrapper.find('[data-filter-severity]').setValue('red')
    expect(wrapper.findAll('[data-alert]').map((r) => r.text())).toHaveLength(2)

    await wrapper.find('[data-filter-source]').setValue('resource')
    const rows = wrapper.findAll('[data-alert]')
    expect(rows).toHaveLength(1)
    expect(rows[0].text()).toContain('开通卡住')
    expect(rows[0].find('[data-source]').text()).toBe('资源')
    expect(wrapper.find('[data-count]').text()).toContain('1 / 3')

    await wrapper.find('[data-filter-severity]').setValue('yellow')
    expect(wrapper.findAll('[data-alert]')).toHaveLength(1)
    expect(wrapper.text()).toContain('实名积压')

    await wrapper.find('[data-filter-source]').setValue('controlplane')
    expect(wrapper.findAll('[data-alert]')).toHaveLength(0)
    expect(wrapper.find('[data-no-match]').exists()).toBe(true)
  })

  it('offers only the sources that are firing', async () => {
    platform(['alert.read'])
    mocks.listAlerts = vi.fn(async () => ({ items: feed().items.filter((a) => a.source === 'resource') }))
    await mountPage(Alerts)
    const values = wrapper.findAll('[data-filter-source] option').map((o) => o.element.value)
    expect(values).toEqual(['', 'resource'])
  })

  it('does not offer silence without alert.write', async () => {
    platform(['alert.read'])
    await mountPage(Alerts)
    expect(wrapper.find('[data-silence]').exists()).toBe(false)
  })

  it('asks before silencing, then sends the hours and shows the episode', async () => {
    platform(['alert.read', 'alert.write'])
    const silenced = {
      ...feed().items[2],
      count: 4,
      first_seen: '2026-11-18T01:00:00Z',
      silence_until: '2099-01-01T00:00:00Z',
    }
    mocks.listAlerts = vi.fn()
      .mockResolvedValueOnce(feed())
      .mockResolvedValueOnce({ items: [silenced], total: 1, todos: [] })
    mocks.silenceAlert = vi.fn(async () => ({ ok: true, hours: 4 }))
    await mountPage(Alerts)
    const row = wrapper.findAll('[data-alert]')[2]
    expect(row.find('[data-silence-hours="4"]').exists()).toBe(true)
    await row.find('[data-silence-hours="4"]').trigger('click')
    await flushPromises()
    settleConfirm(false)
    await flushPromises()
    expect(mocks.silenceAlert).not.toHaveBeenCalled()

    await row.find('[data-silence-hours="4"]').trigger('click')
    await flushPromises()
    settleConfirm(true)
    await flushPromises()
    expect(mocks.silenceAlert).toHaveBeenCalledWith({ id: 'mysql:down', hours: 4 })
    expect(wrapper.find('[data-episode]').text()).toContain('连续 4 次')
    expect(wrapper.find('[data-episode]').text()).toContain('已静默至')
    expect(wrapper.find('[data-silence-clear]').exists()).toBe(true)
  })

  it('shows an error without dropping the loaded list', async () => {
    platform(['alert.read'])
    await mountPage(Alerts)
    mocks.listAlerts = vi.fn(async () => { throw new Error('boom') })
    await wrapper.find('button').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('boom')
    expect(wrapper.findAll('[data-alert]')).toHaveLength(3)
  })
})

describe('AdminDashboard 运行与待办', () => {
  const healthy = (over = {}) => ({
    mysql_ok: true, redis_ok: true, kafka_ok: true, kafka_configured: true, lag: 0, kafka_error: '',
    gpu_used: 0, gpu_capacity: 0, gpu_util: 0, capacity_alert_pct: 90, open_breakers: 0, recon_mismatch: 0, ...over,
  })
  beforeEach(() => {
    mocks.health = vi.fn(async () => healthy())
  })

  it('renders the todos and alerts the server sent, with links', async () => {
    platform(['health.read', 'alert.read', 'provisioning.read'])
    await mountPage(AdminDashboard)
    const todos = wrapper.find('[data-todos]')
    expect(todos.text()).toContain('2 个开通失败')
    expect(todos.text()).toContain('3 份实名待审')
    // no kyc.read: plain text, not a link
    expect(todos.findAll('a').map((a) => a.attributes('href'))).toEqual(['/provisioning'])
    const alerts = wrapper.find('[data-alerts]')
    expect(alerts.text()).toContain('开通卡住')
    expect(alerts.text()).toContain('MySQL 不可用')
    expect(alerts.findAll('a').map((a) => a.attributes('href'))).toEqual(['/provisioning', '/health'])
  })

  it('does not invent todos from health numbers (the server decides)', async () => {
    platform(['health.read', 'alert.read'])
    mocks.health = vi.fn(async () => healthy({ lag: 5000, recon_mismatch: 4, open_breakers: 2, kafka_ok: true }))
    mocks.listAlerts = vi.fn(async () => ({ items: [], total: 0, todos: [] }))
    await mountPage(AdminDashboard)
    const todos = wrapper.find('[data-todos]')
    expect(todos.text()).not.toContain('Kafka')
    expect(todos.text()).not.toContain('积压')
    expect(todos.text()).not.toContain('对账')
    expect(todos.text()).not.toContain('熔断')
    expect(todos.text()).toContain('没有需要立刻处理')
    expect(wrapper.find('[data-alerts]').exists()).toBe(false)
  })

  it('shows Kafka as not configured from the server flag, not from an error string', async () => {
    platform(['health.read', 'alert.read'])
    mocks.health = vi.fn(async () => healthy({ kafka_ok: false, kafka_configured: false, kafka_error: 'no brokers configured' }))
    mocks.listAlerts = vi.fn(async () => ({ items: [], total: 0, todos: [] }))
    await mountPage(AdminDashboard)
    expect(wrapper.text()).toContain('未配置')
    expect(wrapper.find('[data-todos]').text()).not.toContain('计量管道')
  })

  it('colours the GPU meter by the limit the server reports', async () => {
    platform(['health.read', 'alert.read'])
    mocks.listAlerts = vi.fn(async () => ({ items: [], total: 0, todos: [] }))
    mocks.health = vi.fn(async () => healthy({ gpu_used: 85, gpu_capacity: 100, gpu_util: 85, capacity_alert_pct: 85 }))
    await mountPage(AdminDashboard)
    expect(wrapper.find('.meter.danger').exists()).toBe(true)
    wrapper.unmount()
    mocks.health = vi.fn(async () => healthy({ gpu_used: 85, gpu_capacity: 100, gpu_util: 85, capacity_alert_pct: 95 }))
    await mountPage(AdminDashboard)
    expect(wrapper.find('.meter.danger').exists()).toBe(false)
  })
})
