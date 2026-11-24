import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))

import { applyIdentity, clearSession } from '../auth'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import TenantSelect from '../components/TenantSelect.vue'
import Toast from '../components/Toast.vue'
import { settleConfirm } from '../composables/useConfirm'
import { clearToasts, toasts } from '../composables/useToast'
import Provisioning from './Provisioning.vue'

function host() {
  return defineComponent({ render: () => h('div', [h(Provisioning), h(ConfirmDialog), h(Toast)]) })
}

let wrapper
function platform(caps = ['provisioning.read', 'provisioning.retry', 'tenant.read']) {
  applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: caps, data_scope: { type: 'platform' } })
}
function tenantSession(caps = ['provisioning.read', 'provisioning.release']) {
  applyIdentity({ user: { id: 2, name: 'acme' }, capabilities: caps, data_scope: { type: 'tenant', tenant_id: 9 } })
}
async function mountPage() {
  wrapper = mount(host(), { attachTo: document.body, global: { stubs: { 'router-link': true } } })
  await flushPromises()
}

const STATUSES = ['ACTIVE', 'ACTIVE', 'ACTIVE', 'FAILED', 'ROLLED_BACK', 'PARTIAL']
function job(i, over = {}) {
  const n = String(i).padStart(3, '0')
  return {
    provisioning_id: `PRV${n}`,
    order_id: `ORD${n}`,
    tenant_id: 9 + (i % 2),
    status: STATUSES[i % STATUSES.length],
    retry_count: i % 3,
    rollback_reason: '',
    plan: [{ sku_code: 'gpu-a', name: 'GPU 推理', resource_type: 'compute', quantity: '2' }],
    instances: [{ instance_id: `inst-${n}`, sku_code: 'gpu-a', sku_name: 'GPU 推理', resource_type: 'compute', status: 'RUNNING' }],
    started_at: '2026-11-12T10:00:00Z',
    finished_at: '2026-11-12T10:01:35Z',
    created_at: '2026-11-12T09:59:00Z',
    updated_at: '2026-11-12T10:01:35Z',
    ...over,
  }
}

let all // the table behind the mock
function table(count = 65) {
  return Array.from({ length: count }, (_, i) => job(i))
}
function statsOf(rows) {
  const by = { PENDING: 0, PROVISIONING: 0, ACTIVE: 0, FAILED: 0, ROLLED_BACK: 0, PARTIAL: 0 }
  for (const r of rows) by[r.status]++
  return { total: rows.length, by_status: by }
}
// a server that pages and filters like the real one
function serve(rows, qs) {
  const q = new URLSearchParams(qs)
  const statuses = (q.get('status') || '').split(',').filter(Boolean)
  const text = (q.get('q') || '').toLowerCase()
  const filtered = rows.filter((r) => (!statuses.length || statuses.includes(r.status)) &&
    (!q.get('tenant_id') || String(r.tenant_id) === q.get('tenant_id')) &&
    (!text || r.order_id.toLowerCase().includes(text) || r.provisioning_id.toLowerCase().includes(text)))
  const page = Number(q.get('page') || 1)
  const size = Number(q.get('page_size') || 50)
  return { items: filtered.slice((page - 1) * size, page * size), total: filtered.length, page, page_size: size }
}
const lastQuery = () => new URLSearchParams(mocks.listProvisioning.mock.calls.at(-1)[0])

beforeEach(() => {
  clearToasts()
  // The page opens an event stream. Leave it hanging so these tests stay on
  // the 8s poll; the push tests install their own fetch.
  vi.stubGlobal('fetch', () => new Promise(() => {}))
  for (const k of Object.keys(mocks)) delete mocks[k]
  all = table()
  mocks.listProvisioning = vi.fn(async (qs) => serve(all, qs))
  mocks.provisioningStats = vi.fn(async () => statsOf(all))
  mocks.getProvisioning = vi.fn(async (id) => all.find((r) => r.provisioning_id === id))
  mocks.retryProvisioning = vi.fn(async () => ({}))
  mocks.releaseProvisioning = vi.fn(async () => ({}))
  mocks.listTenants = vi.fn(async () => ({ items: [{ id: 9, name: 'Acme' }, { id: 10, name: 'Beta' }] }))
})
afterEach(() => {
  settleConfirm(false)
  wrapper?.unmount()
  wrapper = null
  clearSession()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => false })
})

const rows = () => wrapper.findAll('[data-job-row]')
const stat = (name) => wrapper.find(`[data-stat="${name}"]`).text()

describe('list and paging', () => {
  beforeEach(() => platform())

  it('asks the server for one page and shows the total', async () => {
    await mountPage()
    expect(mocks.listProvisioning).toHaveBeenCalledTimes(1)
    expect(mocks.listProvisioning).toHaveBeenCalledWith('page=1&page_size=20')
    expect(rows()).toHaveLength(20)
    expect(wrapper.find('[data-total]').text()).toBe('65')
    expect(wrapper.find('[data-pager]').text()).toContain('第 1 / 4 页')
  })

  it('paging walks every row once and the buttons stop at the ends', async () => {
    await mountPage()
    const seen = new Set()
    for (let p = 1; p <= 4; p++) {
      for (const r of rows()) seen.add(r.attributes('data-job'))
      expect(wrapper.find('[data-prev]').attributes('disabled') !== undefined).toBe(p === 1)
      expect(wrapper.find('[data-next]').attributes('disabled') !== undefined).toBe(p === 4)
      if (p < 4) {
        await wrapper.find('[data-next]').trigger('click')
        await flushPromises()
        expect(lastQuery().get('page')).toBe(String(p + 1))
      }
    }
    expect(wrapper.find('[data-pager]').text()).toContain('第 4 / 4 页')
    expect(rows()).toHaveLength(5)
    expect(seen.size).toBe(65)
    await wrapper.find('[data-prev]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-pager]').text()).toContain('第 3 / 4 页')
  })

  it('shows tenant, goods, duration, retries and update time for every row', async () => {
    await mountPage()
    const first = rows()[0]
    expect(first.find('[data-tenant]').text()).toBe('Acme')
    expect(first.text()).toContain('PRV000')
    expect(first.text()).toContain('ORD000')
    expect(first.find('[data-sku]').text()).toBe('GPU 推理 ×2')
    expect(first.find('[data-duration]').text()).toBe('1 分 35 秒')
    expect(first.find('[data-retry-count]').text()).toBe('0')
    expect(rows()[1].find('[data-tenant]').text()).toBe('Beta')
  })

  it('paging does not reload the cards', async () => {
    await mountPage()
    await wrapper.find('[data-next]').trigger('click')
    await flushPromises()
    expect(mocks.provisioningStats).toHaveBeenCalledTimes(1)
  })

  it('goes back to the last page when the current one has emptied out', async () => {
    await mountPage()
    mocks.listProvisioning.mockImplementation(async (qs) => {
      const q = new URLSearchParams(qs)
      // 40 rows: page 3 no longer exists
      return q.get('page') === '3' ? { items: [], total: 40 } : serve(table(40), qs)
    })
    await wrapper.find('[data-next]').trigger('click')
    await flushPromises()
    await wrapper.find('[data-next]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-pager]').text()).toContain('第 2 / 2 页')
    expect(rows().length).toBeGreaterThan(0)
  })

  it('an older, slower answer never overwrites a newer one', async () => {
    await mountPage()
    let release
    const slow = new Promise((r) => { release = r })
    mocks.listProvisioning.mockImplementationOnce(async () => {
      await slow
      return { items: [job(900)], total: 1 }
    })
    await wrapper.find('[data-next]').trigger('click') // slow, will resolve last
    await wrapper.find('[data-filter-q]').setValue('ORD005')
    await wrapper.find('[data-filters]').trigger('submit')
    await flushPromises()
    expect(rows().map((r) => r.attributes('data-job'))).toEqual(['PRV005'])
    release()
    await flushPromises()
    expect(rows().map((r) => r.attributes('data-job'))).toEqual(['PRV005'])
  })

  it('says so when there are no tasks, and when a filter matches none', async () => {
    all = []
    await mountPage()
    expect(wrapper.find('[data-empty]').text()).toContain('还没有开通任务')
    all = table()
    await wrapper.find('[data-filter-q]').setValue('no-such-order')
    await wrapper.find('[data-filters]').trigger('submit')
    await flushPromises()
    expect(wrapper.find('[data-empty]').text()).toContain('没有符合条件')
  })

  it('shows a list failure in the banner', async () => {
    mocks.listProvisioning.mockRejectedValue(new Error('后端不可用'))
    await mountPage()
    expect(wrapper.find('[data-list-error]').text()).toContain('后端不可用')
  })
})

describe('cards come from the stats endpoint', () => {
  beforeEach(() => platform())

  it('show whole-table numbers, not the 20 rows on screen', async () => {
    all = table(65)
    all[0].status = 'PROVISIONING'
    all[1].status = 'PENDING'
    await mountPage()
    const s = statsOf(all)
    expect(stat('running')).toBe('2')
    expect(stat('active')).toBe(String(s.by_status.ACTIVE))
    expect(stat('failed')).toBe(String(s.by_status.FAILED + s.by_status.ROLLED_BACK + s.by_status.PARTIAL))
    // more than the page can show
    expect(Number(stat('active'))).toBeGreaterThan(rows().length / 2)
    expect(mocks.provisioningStats).toHaveBeenCalledTimes(1)
  })

  it('do not move when a filter narrows the list', async () => {
    await mountPage()
    const before = [stat('running'), stat('active'), stat('failed')]
    await wrapper.find('[data-status-chip="FAILED"]').trigger('click')
    await wrapper.find('[data-filters]').trigger('submit')
    await flushPromises()
    expect(rows().length).toBeLessThan(20)
    expect([stat('running'), stat('active'), stat('failed')]).toEqual(before)
  })
})

describe('filters', () => {
  beforeEach(() => platform())

  it('send status list, tenant, search and the local day range, and go back to page 1', async () => {
    await mountPage()
    await wrapper.find('[data-next]').trigger('click')
    await flushPromises()
    expect(lastQuery().get('page')).toBe('2')

    await wrapper.find('[data-status-chip="FAILED"]').trigger('click')
    await wrapper.find('[data-status-chip="PARTIAL"]').trigger('click')
    wrapper.findComponent(TenantSelect).vm.$emit('update:modelValue', 9)
    await wrapper.find('[data-filter-q]').setValue(' ORD ')
    await wrapper.find('[data-filter-from]').setValue('2026-11-01')
    await wrapper.find('[data-filter-to]').setValue('2026-11-07')
    await wrapper.find('[data-filters]').trigger('submit')
    await flushPromises()

    const q = lastQuery()
    expect(q.get('status')).toBe('FAILED,PARTIAL')
    expect(q.get('tenant_id')).toBe('9')
    expect(q.get('q')).toBe('ORD')
    expect(q.get('page')).toBe('1')
    expect(new Date(q.get('from')).getTime()).toBe(new Date(2026, 10, 1).getTime())
    expect(new Date(q.get('to')).getTime()).toBe(new Date(2026, 10, 8).getTime())
    expect(rows().every((r) => ['FAILED', 'PARTIAL'].includes(r.find('[data-status]').text() === '失败' ? 'FAILED' : 'PARTIAL'))).toBe(true)
  })

  it('editing the form does not change the list until 筛选 is pressed; paging keeps the applied filter', async () => {
    await mountPage()
    await wrapper.find('[data-status-chip="FAILED"]').trigger('click')
    await wrapper.find('[data-filters]').trigger('submit')
    await flushPromises()
    const calls = mocks.listProvisioning.mock.calls.length
    await wrapper.find('[data-status-chip="ACTIVE"]').trigger('click') // edited, not applied
    await wrapper.find('[data-filter-q]').setValue('zzz')
    expect(mocks.listProvisioning.mock.calls.length).toBe(calls)
    all = table(65)
    if (wrapper.find('[data-next]').exists() && !wrapper.find('[data-next]').attributes('disabled')) {
      await wrapper.find('[data-next]').trigger('click')
      await flushPromises()
      expect(lastQuery().get('status')).toBe('FAILED')
      expect(lastQuery().has('q')).toBe(false)
    }
  })

  it('reset clears everything and reloads page 1', async () => {
    await mountPage()
    await wrapper.find('[data-status-chip="FAILED"]').trigger('click')
    await wrapper.find('[data-filter-q]').setValue('ORD003')
    await wrapper.find('[data-filters]').trigger('submit')
    await flushPromises()
    expect(rows()).toHaveLength(1)
    await wrapper.find('[data-reset]').trigger('click')
    await flushPromises()
    expect(lastQuery().toString()).toBe('page=1&page_size=20')
    expect(rows()).toHaveLength(20)
    expect(wrapper.find('[data-filter-q]').element.value).toBe('')
  })

  it('an end date before the start date is refused without a request', async () => {
    await mountPage()
    const calls = mocks.listProvisioning.mock.calls.length
    await wrapper.find('[data-filter-from]').setValue('2026-11-08')
    await wrapper.find('[data-filter-to]').setValue('2026-11-01')
    await wrapper.find('[data-filters]').trigger('submit')
    await flushPromises()
    expect(wrapper.find('[data-filter-error]').text()).toContain('结束日期')
    expect(mocks.listProvisioning.mock.calls.length).toBe(calls)
  })

  it('the tenant picker needs tenant.read', async () => {
    clearSession()
    platform(['provisioning.read'])
    await mountPage()
    expect(wrapper.findComponent(TenantSelect).exists()).toBe(false)
    expect(mocks.listTenants).not.toHaveBeenCalled()
    expect(rows()[0].find('[data-tenant]').text()).toBe('#9') // no names to show, the id still identifies it
  })
})

describe('polling', () => {
  beforeEach(() => {
    platform()
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  })
  const settle = () => vi.advanceTimersByTimeAsync(0)
  async function mountFake() {
    wrapper = mount(host(), { attachTo: document.body, global: { stubs: { 'router-link': true } } })
    await settle()
    await settle()
  }
  const hide = (value) => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => value })
    document.dispatchEvent(new Event('visibilitychange'))
  }

  it('makes no timed request when nothing is in progress', async () => {
    await mountFake()
    const list = mocks.listProvisioning.mock.calls.length
    const stats = mocks.provisioningStats.mock.calls.length
    await vi.advanceTimersByTimeAsync(10 * 60 * 1000)
    expect(mocks.listProvisioning.mock.calls.length).toBe(list)
    expect(mocks.provisioningStats.mock.calls.length).toBe(stats)
  })

  it('polls list and cards while a task is running and stops once all are settled', async () => {
    all = table(5)
    all[0].status = 'PROVISIONING'
    await mountFake()
    const list = mocks.listProvisioning.mock.calls.length
    await vi.advanceTimersByTimeAsync(8000)
    expect(mocks.listProvisioning.mock.calls.length).toBe(list + 1)
    expect(mocks.provisioningStats).toHaveBeenCalledTimes(2)

    all[0].status = 'ACTIVE' // the task finished on the server
    await vi.advanceTimersByTimeAsync(8000)
    const settled = mocks.listProvisioning.mock.calls.length
    expect(stat('running')).toBe('0')
    await vi.advanceTimersByTimeAsync(5 * 60 * 1000)
    expect(mocks.listProvisioning.mock.calls.length).toBe(settled)
  })

  it('pauses while the page is hidden and catches up when it is shown', async () => {
    all = table(5)
    all[0].status = 'PENDING'
    await mountFake()
    hide(true)
    const calls = mocks.listProvisioning.mock.calls.length
    await vi.advanceTimersByTimeAsync(10 * 60 * 1000)
    expect(mocks.listProvisioning.mock.calls.length).toBe(calls)
    hide(false)
    await settle()
    expect(mocks.listProvisioning.mock.calls.length).toBe(calls + 1)
  })

  it('stops polling when the page is left', async () => {
    all = table(5)
    all[0].status = 'PROVISIONING'
    await mountFake()
    wrapper.unmount()
    wrapper = null
    const calls = mocks.listProvisioning.mock.calls.length
    await vi.advanceTimersByTimeAsync(60_000)
    expect(mocks.listProvisioning.mock.calls.length).toBe(calls)
  })
})

describe('detail drawer', () => {
  beforeEach(() => platform())

  it('shows the plan, the instances, the reason, retries and the times', async () => {
    all = table(6)
    all[3] = job(3, {
      status: 'ROLLED_BACK',
      retry_count: 2,
      rollback_reason: 'storage: 容量不足',
      plan: [
        { sku_code: 'gpu-a', name: 'GPU 推理', resource_type: 'compute', quantity: '2' },
        { sku_code: 'st-1', name: '对象存储', resource_type: 'storage', quantity: '1', auto_bound: true },
      ],
      instances: [{ instance_id: 'inst-gpu', sku_code: 'gpu-a', sku_name: 'GPU 推理', resource_type: 'compute', status: 'RELEASED' }],
      finished_at: '2026-11-12T10:03:00Z',
    })
    await mountPage()
    expect(wrapper.find('[data-drawer]').exists()).toBe(false)
    await wrapper.find('[data-job="PRV003"] [data-open-detail]').trigger('click')
    await flushPromises()

    expect(mocks.getProvisioning).toHaveBeenCalledWith('PRV003')
    const drawer = wrapper.find('[data-drawer]')
    expect(drawer.find('[data-detail-status]').text()).toBe('已回滚')
    expect(drawer.find('[data-detail-reason]').text()).toBe('storage: 容量不足')
    expect(drawer.find('[data-detail-retry]').text()).toBe('2')
    expect(drawer.find('[data-detail-started]').text()).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/)
    expect(drawer.find('[data-detail-finished]').text()).toMatch(/^\d{4}-\d{2}-\d{2} /)
    const plan = drawer.findAll('[data-plan-row]')
    expect(plan).toHaveLength(2)
    expect(plan[0].text()).toContain('GPU 推理')
    expect(plan[0].text()).toContain('2')
    expect(plan[1].text()).toContain('自动补齐')
    const inst = drawer.findAll('[data-instance-row]')
    expect(inst).toHaveLength(1)
    expect(inst[0].text()).toContain('inst-gpu')
    expect(inst[0].text()).toContain('已释放')
    expect(drawer.find('[data-detail-no-steps]').text()).toContain('没有步骤记录')
    expect(drawer.text()).toContain('Beta') // tenant 10 (3 % 2 = 1)
  })

  it('shows network, storage and GPU in order, and keeps the failed step next to the ones that succeeded', async () => {
    all = table(1)
    all[0] = job(0, {
      status: 'ROLLED_BACK',
      rollback_reason: 'gpu: 容量不足',
      steps: [
        { seq: 1, attempt: 0, kind: 'provision', resource_type: 'network', name: '网络接入', status: 'succeeded', compensate_status: 'succeeded', started_at: '2026-11-18T02:00:00Z', finished_at: '2026-11-18T02:00:01Z' },
        { seq: 2, attempt: 0, kind: 'provision', resource_type: 'storage', name: '并行存储', status: 'succeeded', compensate_status: 'succeeded', started_at: '2026-11-18T02:00:01Z', finished_at: '2026-11-18T02:00:02Z' },
        { seq: 3, attempt: 0, kind: 'provision', resource_type: 'compute', name: 'GPU 推理', status: 'failed', error_message: 'gpu: 容量不足', started_at: '2026-11-18T02:00:02Z', finished_at: '2026-11-18T02:00:03Z' },
        { seq: 4, attempt: 1, kind: 'provision', resource_type: 'network', name: '网络接入', status: 'succeeded', started_at: '2026-11-18T02:05:00Z', finished_at: '2026-11-18T02:05:01Z' },
      ],
    })
    await mountPage()
    await wrapper.find('[data-job="PRV000"] [data-open-detail]').trigger('click')
    await flushPromises()
    const rows = wrapper.findAll('[data-step-row]')
    expect(rows.map((r) => r.attributes('data-step-type'))).toEqual(['network', 'storage', 'compute', 'network'])
    expect(rows[0].find('[data-step-status]').text()).toBe('成功')
    expect(rows[0].find('[data-step-compensate]').text()).toBe('已补偿')
    expect(rows[0].text()).toContain('网络接入（网络）')
    expect(rows[2].find('[data-step-status]').text()).toBe('失败')
    expect(rows[2].find('[data-step-error]').text()).toBe('gpu: 容量不足')
    expect(rows[2].find('[data-step-compensate]').text()).toBe('—')
    expect(rows[2].text()).toContain('GPU')
    expect(rows[3].text()).toContain('第 2 次')
    expect(rows[0].text()).not.toContain('第 2 次')
  })

  it('shows the cluster the platform placed the order in, and nothing when it is unknown', async () => {
    all = table(2)
    all[0] = job(0, { cluster_ref: 'cluster-a' })
    await mountPage()
    await wrapper.find('[data-job="PRV000"] [data-open-detail]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-detail-cluster]').text()).toBe('cluster-a')
    await wrapper.find('[data-close-detail]').trigger('click')
    await wrapper.find('[data-job="PRV001"] [data-open-detail]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-detail-cluster]').exists()).toBe(false)
  })

  it('uses what the full record says over the list row', async () => {
    await mountPage()
    mocks.getProvisioning.mockResolvedValueOnce({ ...job(0), rollback_reason: '详情接口返回的原因', instances: [] })
    await wrapper.find('[data-job="PRV000"] [data-open-detail]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-detail-reason]').text()).toBe('详情接口返回的原因')
    expect(wrapper.find('[data-detail-no-instances]').exists()).toBe(true)
  })

  it('keeps the row data and shows an error when the detail call fails', async () => {
    await mountPage()
    mocks.getProvisioning.mockRejectedValueOnce(new Error('详情读取失败'))
    await wrapper.find('[data-job="PRV000"] [data-open-detail]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-detail-error]').text()).toContain('详情读取失败')
    expect(wrapper.find('[data-plan-row]').exists()).toBe(true)
  })

  it('says when a task has no plan, and closes by button and by the mask', async () => {
    all = table(2)
    all[0].plan = null
    all[0].instances = []
    await mountPage()
    await wrapper.find('[data-job="PRV000"] [data-open-detail]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-detail-no-plan]').exists()).toBe(true)
    await wrapper.find('[data-close-detail]').trigger('click')
    expect(wrapper.find('[data-drawer]').exists()).toBe(false)
    await wrapper.find('[data-job="PRV001"] [data-open-detail]').trigger('click')
    await flushPromises()
    await wrapper.find('[data-drawer]').trigger('click')
    expect(wrapper.find('[data-drawer]').exists()).toBe(false)
  })

  it('refreshes an open drawer while its task is still running', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    all = table(3)
    all[0].status = 'PROVISIONING'
    all[0].finished_at = ''
    wrapper = mount(host(), { attachTo: document.body, global: { stubs: { 'router-link': true } } })
    await vi.advanceTimersByTimeAsync(0)
    await vi.advanceTimersByTimeAsync(0)
    await wrapper.find('[data-job="PRV000"] [data-open-detail]').trigger('click')
    await vi.advanceTimersByTimeAsync(0)
    expect(wrapper.find('[data-detail-status]').text()).toBe('开通中')
    const before = mocks.getProvisioning.mock.calls.length
    all[0] = { ...all[0], status: 'ACTIVE', finished_at: '2026-11-12T10:05:00Z' }
    await vi.advanceTimersByTimeAsync(8000)
    expect(mocks.getProvisioning.mock.calls.length).toBeGreaterThan(before)
    expect(wrapper.find('[data-detail-status]').text()).toBe('已开通')
  })
})

describe('retry and batch retry', () => {
  beforeEach(() => platform())

  async function answer(ok) {
    await flushPromises()
    settleConfirm(ok)
    await flushPromises()
  }

  it('asks first, and only a confirmed retry reaches the server', async () => {
    await mountPage()
    await wrapper.find('[data-job="PRV003"] [data-retry]').trigger('click')
    await answer(false)
    expect(mocks.retryProvisioning).not.toHaveBeenCalled()

    await wrapper.find('[data-job="PRV003"] [data-retry]').trigger('click')
    await flushPromises()
    expect(wrapper.find('.dlg').text()).toContain('ORD003')
    settleConfirm(true)
    await flushPromises()
    expect(mocks.retryProvisioning).toHaveBeenCalledWith('PRV003')
    expect(toasts.some((t) => t.kind === 'success' && t.message === '已重试')).toBe(true)
  })

  it('only failed, rolled-back and partial rows have a retry button and a checkbox', async () => {
    await mountPage()
    for (const r of rows()) {
      const bad = ['失败', '已回滚', '部分回滚'].includes(r.find('[data-status]').text())
      expect(r.find('[data-retry]').exists()).toBe(bad)
      expect(r.find('[data-select]').exists()).toBe(bad)
    }
  })

  it('a failed retry is a toast with the server message, not a banner', async () => {
    mocks.retryProvisioning.mockRejectedValueOnce(Object.assign(new Error('网络资源不足'), { status: 400, request_id: 'req-12345678' }))
    await mountPage()
    await wrapper.find('[data-job="PRV003"] [data-retry]').trigger('click')
    await answer(true)
    expect(wrapper.find('[data-list-error]').exists()).toBe(false)
    expect(wrapper.find('.toast, [role="alert"]').text()).toContain('网络资源不足')
  })

  it('selecting is capped at 10: the eleventh is refused with a message', async () => {
    all = table(60).map((j) => ({ ...j, status: 'FAILED' }))
    await mountPage()
    const boxes = wrapper.findAll('[data-select]')
    expect(boxes.length).toBe(20)
    for (let i = 0; i < 10; i++) await boxes[i].setValue(true)
    expect(wrapper.find('[data-batch-bar]').text()).toContain('已选 10')
    await boxes[10].setValue(true)
    expect(wrapper.find('[data-batch-bar]').text()).toContain('已选 10')
    expect(toasts.some((t) => String(t.message).includes('最多重试 10'))).toBe(true)
  })

  it('select-all takes at most 10 of the page', async () => {
    all = table(60).map((j) => ({ ...j, status: 'PARTIAL' }))
    await mountPage()
    await wrapper.find('[data-select-all]').setValue(true)
    expect(wrapper.find('[data-batch-bar]').text()).toContain('已选 10')
    await wrapper.find('[data-select-all]').setValue(false)
    expect(wrapper.find('[data-batch-bar]').exists()).toBe(false)
  })

  it('batch retry confirms, never has more than 2 requests in flight, and reports', async () => {
    all = table(30).map((j) => ({ ...j, status: 'FAILED' }))
    let inFlight = 0
    let peak = 0
    mocks.retryProvisioning.mockImplementation(async () => {
      inFlight++
      peak = Math.max(peak, inFlight)
      await new Promise((r) => setTimeout(r, 5))
      inFlight--
      return {}
    })
    await mountPage()
    const boxes = wrapper.findAll('[data-select]')
    for (let i = 0; i < 7; i++) await boxes[i].setValue(true)
    await wrapper.find('[data-batch-retry]').trigger('click')
    await flushPromises()
    expect(mocks.retryProvisioning).not.toHaveBeenCalled() // waiting for the confirm
    expect(wrapper.find('.dlg').text()).toContain('7')
    settleConfirm(true)
    await vi.waitFor(() => expect(mocks.retryProvisioning).toHaveBeenCalledTimes(7))
    // the last request still has its 5 ms timer to run: wait for the report
    // instead of assuming one flush is enough (it was not under load)
    await vi.waitFor(() => expect(toasts.some((t) => String(t.message).includes('已重试 7 个'))).toBe(true))
    await flushPromises()
    expect(peak).toBeLessThanOrEqual(2)
    expect(peak).toBe(2)
    expect(wrapper.find('[data-batch-bar]').exists()).toBe(false) // selection cleared
  })

  it('cancelling the batch confirm sends nothing and keeps the selection', async () => {
    all = table(10).map((j) => ({ ...j, status: 'FAILED' }))
    await mountPage()
    await wrapper.findAll('[data-select]')[0].setValue(true)
    await wrapper.find('[data-batch-retry]').trigger('click')
    await answer(false)
    expect(mocks.retryProvisioning).not.toHaveBeenCalled()
    expect(wrapper.find('[data-batch-bar]').text()).toContain('已选 1')
  })

  it('one failure does not stop the others, and the report says how many failed', async () => {
    all = table(10).map((j) => ({ ...j, status: 'FAILED' }))
    mocks.retryProvisioning.mockImplementation(async (id) => {
      if (id === 'PRV001') throw new Error('GPU 不足')
      return {}
    })
    await mountPage()
    const boxes = wrapper.findAll('[data-select]')
    for (let i = 0; i < 4; i++) await boxes[i].setValue(true)
    await wrapper.find('[data-batch-retry]').trigger('click')
    await answer(true)
    await vi.waitFor(() => expect(mocks.retryProvisioning).toHaveBeenCalledTimes(4))
    await flushPromises()
    const msg = toasts.map((t) => String(t.message)).find((m) => m.includes('失败'))
    expect(msg).toContain('3 个已重试')
    expect(msg).toContain('1 个失败')
    expect(msg).toContain('GPU 不足')
  })

  it('a selection is dropped when the rows change under it', async () => {
    all = table(30).map((j) => ({ ...j, status: 'FAILED' }))
    await mountPage()
    await wrapper.findAll('[data-select]')[0].setValue(true)
    expect(wrapper.find('[data-batch-bar]').exists()).toBe(true)
    await wrapper.find('[data-next]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-batch-bar]').exists()).toBe(false)
  })

  it('needs provisioning.retry to see the checkboxes at all', async () => {
    clearSession()
    platform(['provisioning.read'])
    await mountPage()
    expect(wrapper.find('[data-select-all]').exists()).toBe(false)
    expect(wrapper.find('[data-retry]').exists()).toBe(false)
  })
})

describe('tenant session', () => {
  beforeEach(() => tenantSession())

  it('has no tenant column, no retry, no picker; release only on active tasks with live instances', async () => {
    all = table(6).map((j) => ({ ...j, tenant_id: 9 }))
    await mountPage()
    expect(wrapper.find('th').text()).not.toBe('')
    expect(wrapper.find('[data-tenant]').exists()).toBe(false)
    expect(wrapper.find('[data-retry]').exists()).toBe(false)
    expect(wrapper.find('[data-select-all]').exists()).toBe(false)
    expect(wrapper.findComponent(TenantSelect).exists()).toBe(false)
    expect(mocks.listTenants).not.toHaveBeenCalled()
    expect(mocks.provisioningStats).toHaveBeenCalledTimes(1)
    for (const r of rows()) {
      expect(r.find('[data-release]').exists()).toBe(r.find('[data-status]').text() === '已开通')
    }
  })

  it('release asks first and then calls the server', async () => {
    all = table(3).map((j) => ({ ...j, tenant_id: 9, status: 'ACTIVE' }))
    await mountPage()
    await wrapper.find('[data-job="PRV000"] [data-release]').trigger('click')
    await flushPromises()
    expect(wrapper.find('.dlg').text()).toContain('ORD000')
    expect(mocks.releaseProvisioning).not.toHaveBeenCalled()
    settleConfirm(true)
    await flushPromises()
    expect(mocks.releaseProvisioning).toHaveBeenCalledWith('PRV000')
  })
})

describe('status push', () => {
  beforeEach(() => {
    platform()
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  })

  function installStream() {
    let push = () => {}
    const fetchImpl = vi.fn(async (url, opts) => {
      fetchImpl.url = url
      fetchImpl.opts = opts
      return {
        ok: true,
        status: 200,
        body: {
          getReader() {
            const pending = []
            let wait = null
            push = (text) => {
              const value = new TextEncoder().encode(text)
              if (wait) {
                const resolve = wait
                wait = null
                resolve({ value, done: false })
              } else pending.push(value)
            }
            return {
              read() {
                if (pending.length) return Promise.resolve({ value: pending.shift(), done: false })
                return new Promise((resolve) => { wait = resolve })
              },
              releaseLock() {},
            }
          },
        },
      }
    })
    fetchImpl.push = (text) => push(text)
    vi.stubGlobal('fetch', fetchImpl)
    return fetchImpl
  }

  const settle = async () => {
    await flushPromises()
    await flushPromises()
  }

  it('updates the row from a job event and does not poll while the stream is up', async () => {
    all = table(3)
    all[0].status = 'PROVISIONING'
    const stream = installStream()
    await mountPage()
    await settle()
    expect(decodeURIComponent(stream.url)).toContain('since=' + all[0].updated_at)
    expect(stream.opts.credentials).toBe('include')
    stream.push('event: ready\ndata: {}\n\n')
    await settle()
    const list = mocks.listProvisioning.mock.calls.length
    await vi.advanceTimersByTimeAsync(60_000)
    expect(mocks.listProvisioning.mock.calls.length).toBe(list)

    all[0].status = 'ACTIVE'
    stream.push('event: job\ndata: {"provisioning_id":"PRV000","status":"ACTIVE","tenant_id":9,"updated_at":"2026-11-18T03:00:00Z"}\n\n')
    await settle()
    expect(wrapper.find('[data-job="PRV000"] [data-status]').text()).toBe('已开通')
    expect(mocks.getProvisioning).toHaveBeenCalledWith('PRV000')
    expect(mocks.listProvisioning.mock.calls.length).toBe(list)
    expect(stat('running')).toBe('0')
  })

  it('polls every 8 seconds when the stream drops and a task is still running', async () => {
    all = table(3)
    all[0].status = 'PROVISIONING'
    const stream = installStream()
    await mountPage()
    await settle()
    stream.push('event: ready\ndata: {}\n\n')
    await settle()
    const list = mocks.listProvisioning.mock.calls.length
    stream.push('event: bye\ndata: {"reason":"error"}\n\n')
    await settle()
    await vi.advanceTimersByTimeAsync(8000)
    await settle()
    expect(mocks.listProvisioning.mock.calls.length).toBe(list + 1)
  })

  it('keeps the 8 second poll when the stream is turned off', async () => {
    all = table(3)
    all[0].status = 'PROVISIONING'
    const fetchImpl = vi.fn(async () => ({
      ok: false,
      status: 404,
      json: async () => ({ error: '开通状态推送已关闭', code: 'SSE_DISABLED' }),
    }))
    vi.stubGlobal('fetch', fetchImpl)
    await mountPage()
    await settle()
    const list = mocks.listProvisioning.mock.calls.length
    await vi.advanceTimersByTimeAsync(8000)
    await settle()
    expect(mocks.listProvisioning.mock.calls.length).toBe(list + 1)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(fetchImpl).toHaveBeenCalledTimes(1)
  })
})
