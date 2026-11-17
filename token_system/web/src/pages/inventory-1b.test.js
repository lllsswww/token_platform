import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))

import { applyIdentity, clearSession } from '../auth'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import Toast from '../components/Toast.vue'
import { settleConfirm } from '../composables/useConfirm'
import { clearToasts, toasts } from '../composables/useToast'
import ComputePools from './ComputePools.vue'
import Inventory from './Inventory.vue'

function host(Page) {
  return defineComponent({ render: () => h('div', [h(Page), h(ConfirmDialog), h(Toast)]) })
}

let wrapper
function platform(caps) {
  applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: caps, data_scope: { type: 'platform' } })
}
async function mountPage(Page) {
  wrapper = mount(host(Page), { attachTo: document.body, global: { stubs: { 'router-link': true } } })
  await flushPromises()
}
const summaryFixture = () => ({
  generated_at: '2026-11-12T06:00:00Z',
  max_age_sec: 60,
  watermark_pct: 10,
  storage: [
    // free 1000, held 200, watermark 100 -> sellable 700
    { id: 7, cluster_ref: 'c1', storage_class: 'vast', protocol: 'nfs', fabric: '', network_id: '', endpoint: '10.0.0.1', capacity_total_gb: 5000, capacity_free_gb: 1000, reserved_gb: 200, watermark_gb: 100, sellable_gb: 700, throughput_mbps: 8000, attached: true, fresh: true, age_sec: 12, state: 'ok' },
    { id: 8, cluster_ref: 'c1', storage_class: 'old', protocol: 'nfs', fabric: '', network_id: '', endpoint: '', capacity_total_gb: 100, capacity_free_gb: 50, reserved_gb: 0, watermark_gb: 5, sellable_gb: 0, throughput_mbps: 100, attached: true, fresh: false, age_sec: 600, state: 'stale' },
  ],
  network: [
    { id: 4, cluster_ref: 'c1', fabric: 'ib', network_id: 'pk1', bandwidth_mbps: 10000, reserved_mbps: 2500, watermark_mbps: 1000, sellable_mbps: 6500, fresh: true, age_sec: 5, state: 'ok' },
  ],
  gpu: {
    total: 3, idle: 2, allocated: 1, unhealthy: 0, draining: 0, sellable: 2,
    groups: [
      { cluster_ref: 'c1', node_name: 'node-a', model: 'A100', memory_gb: 80, total: 2, idle: 1, allocated: 1, unhealthy: 0, draining: 0, sellable: 1, fresh: true, age_sec: 3 },
      { cluster_ref: 'c1', node_name: 'node-b', model: 'A100', memory_gb: 80, total: 1, idle: 1, allocated: 0, unhealthy: 0, draining: 0, sellable: 1, fresh: true, age_sec: 3 },
    ],
  },
})

beforeEach(() => {
  clearToasts()
  for (const k of Object.keys(mocks)) delete mocks[k]
  mocks.getInventorySummary = vi.fn(async () => summaryFixture())
  mocks.getInventory = vi.fn(async () => ({
    gpus: [
      { cluster_ref: 'c1', node_name: 'node-a', model: 'A100', device_uuid: 'GPU-1', status: 'idle', mig_profile: '', observed_at: '2026-11-12T06:00:00Z' },
      { cluster_ref: 'c1', node_name: 'node-a', model: 'A100', device_uuid: 'GPU-2', status: 'allocated', mig_profile: '', observed_at: '2026-11-12T06:00:00Z' },
      { cluster_ref: 'c1', node_name: 'node-b', model: 'A100', device_uuid: 'GPU-3', status: 'idle', mig_profile: '', observed_at: '2026-11-12T06:00:00Z' },
    ],
  }))
  mocks.postInventory = vi.fn(async () => ({ ok: true }))
})
afterEach(() => {
  settleConfirm(false)
  wrapper?.unmount()
  wrapper = null
  clearSession()
})

describe('Inventory page', () => {
  beforeEach(() => platform(['compute.pool.read', 'compute.pool.write']))

  it('shows the three classes with the numbers the server computed', async () => {
    await mountPage(Inventory)
    expect(mocks.getInventorySummary).toHaveBeenCalledTimes(1)
    const text = wrapper.text()
    expect(text).toContain('GPU 2')
    expect(text).toContain('存储 2')
    expect(text).toContain('网络 1')

    // GPU tab (default): one row per node, sellable column
    const gpuRows = wrapper.findAll('[data-gpu-row]')
    expect(gpuRows).toHaveLength(2)
    expect(gpuRows[0].text()).toContain('node-a')
    expect(gpuRows[0].find('[data-sellable]').text()).toBe('1')

    await wrapper.find('[data-tab="storage"]').trigger('click')
    const rows = wrapper.findAll('[data-storage-row]')
    expect(rows).toHaveLength(2)
    const vast = rows.find((r) => r.text().includes('vast'))
    expect(vast.text()).toContain('1,000 GB')
    expect(vast.text()).toContain('200 GB')
    expect(vast.text()).toContain('100 GB')
    expect(vast.find('[data-sellable]').text()).toBe('700 GB')
    expect(vast.find('[data-age]').text()).toBe('12 秒前')

    await wrapper.find('[data-tab="network"]').trigger('click')
    const net = wrapper.find('[data-network-row]')
    expect(net.find('[data-sellable]').text()).toBe('6,500 Mbps')
  })

  it('a stale row is red and says it takes no part in allocation', async () => {
    await mountPage(Inventory)
    await wrapper.find('[data-tab="storage"]').trigger('click')
    const old = wrapper.findAll('[data-storage-row]').find((r) => r.text().includes('old'))
    expect(old.classes()).toContain('inv-row-stale')
    expect(old.find('[data-age]').classes()).toContain('inv-stale')
    expect(old.find('[data-age]').text()).toBe('10 分钟前')
    expect(old.find('[data-state]').text()).toBe('已过期，不参与分配')
    expect(old.find('[data-state]').classes()).toContain('danger-badge')
    expect(old.find('[data-sellable]').text()).toBe('0 GB')

    const fresh = wrapper.findAll('[data-storage-row]').find((r) => r.text().includes('vast'))
    expect(fresh.classes()).not.toContain('inv-row-stale')
    expect(fresh.find('[data-state]').text()).toBe('正常')

    // the summary card counts it and the tab label points at it
    expect(wrapper.find('[data-stale-total]').text()).toBe('1 项已过期')
    expect(wrapper.find('[data-tab="storage"]').text()).toContain('1 过期')
    expect(wrapper.find('[data-tab="gpu"]').text()).not.toContain('过期')
  })

  it('all fresh reads as such', async () => {
    mocks.getInventorySummary = vi.fn(async () => {
      const s = summaryFixture()
      s.storage = s.storage.slice(0, 1)
      return s
    })
    await mountPage(Inventory)
    expect(wrapper.find('[data-stale-total]').text()).toBe('全部新鲜')
    expect(wrapper.find('[data-storage-sellable]').text()).toBe('700 GB')
  })

  it('shows GPU device detail on demand, only for that node', async () => {
    await mountPage(Inventory)
    expect(mocks.getInventory).not.toHaveBeenCalled()
    await wrapper.findAll('[data-devices]')[0].trigger('click')
    await flushPromises()
    expect(mocks.getInventory).toHaveBeenCalledTimes(1)
    const detail = wrapper.find('[data-device-row]')
    expect(detail.text()).toContain('GPU-1')
    expect(detail.text()).toContain('GPU-2')
    expect(detail.text()).not.toContain('GPU-3')
    await wrapper.findAll('[data-devices]')[0].trigger('click')
    expect(wrapper.find('[data-device-row]').exists()).toBe(false)
  })

  it('a failed load shows the reason in a banner', async () => {
    mocks.getInventorySummary = vi.fn(async () => {
      const e = new Error('inventory is not configured')
      e.code = 'INVENTORY_NOT_CONFIGURED'
      throw e
    })
    await mountPage(Inventory)
    expect(wrapper.find('.alert.err').exists()).toBe(true)
    expect(wrapper.find('.alert.err').text()).toContain('inventory is not configured')
  })

  it('without compute.pool.write there is no manual report button', async () => {
    platform(['compute.pool.read'])
    await mountPage(Inventory)
    expect(wrapper.find('[data-open-report]').exists()).toBe(false)
    expect(wrapper.find('[data-report-panel]').exists()).toBe(false)
  })

  describe('manual report', () => {
    async function openForm() {
      await mountPage(Inventory)
      await wrapper.find('[data-open-report]').trigger('click')
      expect(wrapper.find('[data-report-panel]').exists()).toBe(true)
    }
    const confirmBtn = () => wrapper.find('.dlg-actions button.btn:not(.secondary)')
    const cancelBtn = () => wrapper.find('.dlg-actions button.secondary')

    it('checks the form first and sends nothing when it is wrong', async () => {
      await openForm()
      await wrapper.find('[data-report-panel] form').trigger('submit')
      await flushPromises()
      expect(wrapper.find('[data-form-error]').text()).toContain('集群引用')
      expect(mocks.postInventory).not.toHaveBeenCalled()
      expect(wrapper.find('.dlg').exists()).toBe(false)

      await wrapper.find('#inv-cluster').setValue('c1')
      await wrapper.find('[data-report-panel] form').trigger('submit')
      expect(wrapper.find('[data-form-error]').text()).toContain('至少勾选一类')
    })

    it('asks for confirmation with the impact; cancel sends nothing', async () => {
      await openForm()
      await wrapper.find('#inv-cluster').setValue('c1')
      await wrapper.find('[data-with="storage"]').setValue(true)
      await wrapper.find('[data-storage-total]').setValue('100')
      await wrapper.find('[data-storage-free]').setValue('40')
      await wrapper.find('[data-report-panel] form').trigger('submit')
      await flushPromises()
      const dlg = wrapper.find('.dlg')
      expect(dlg.exists()).toBe(true)
      expect(dlg.text()).toContain('c1')
      expect(dlg.text()).toContain('整体替换')
      expect(dlg.text()).toContain('GPU 卡：这次不上报')
      await cancelBtn().trigger('click')
      await flushPromises()
      expect(mocks.postInventory).not.toHaveBeenCalled()
    })

    it('sends the report once confirmed, then the page shows the new data at once', async () => {
      await openForm()
      await wrapper.find('#inv-cluster').setValue('c1')
      await wrapper.find('[data-with="gpu"]').setValue(true)
      const inputs = wrapper.findAll('[data-report-panel] fieldset')[0].findAll('input[type="text"], input:not([type])')
      await inputs[0].setValue('node-01')
      await inputs[1].setValue('A100')
      await wrapper.find('[data-gpu-idle]').setValue('2')
      await wrapper.find('[data-report-panel] form').trigger('submit')
      await flushPromises()
      expect(wrapper.find('.dlg').text()).toContain('计算池')
      expect(confirmBtn().exists()).toBe(true)
      expect(mocks.getInventorySummary).toHaveBeenCalledTimes(1)

      mocks.getInventorySummary = vi.fn(async () => {
        const s = summaryFixture()
        s.gpu.sellable = 99
        s.gpu.total = 99
        return s
      })
      await confirmBtn().trigger('click')
      await flushPromises()

      expect(mocks.postInventory).toHaveBeenCalledTimes(1)
      const body = mocks.postInventory.mock.calls[0][0]
      expect(body.cluster_ref).toBe('c1')
      expect(body.gpus).toHaveLength(2)
      expect(body.gpus.every((g) => g.status === 'idle' && g.node_name === 'node-01' && g.model === 'A100')).toBe(true)
      expect('storage' in body).toBe(false)
      expect(toasts.map((t) => t.kind)).toEqual(['success'])
      // refreshed right away, without waiting for the next poll
      expect(mocks.getInventorySummary).toHaveBeenCalledTimes(1)
      expect(wrapper.find('.hero-money').text()).toContain('99')
    })

    it('a failed submit is a Toast and keeps the form', async () => {
      mocks.postInventory = vi.fn(async () => {
        const e = new Error('bad report')
        e.request_id = 'req-12345678'
        throw e
      })
      await openForm()
      await wrapper.find('[data-mode="json"]').trigger('click')
      await wrapper.find('[data-json]').setValue('{"cluster_ref":"c1","network":[{"fabric":"ib","network_id":"pk1","bandwidth_mbps":1000,"healthy":true}]}')
      await wrapper.find('[data-report-panel] form').trigger('submit')
      await flushPromises()
      await confirmBtn().trigger('click')
      await flushPromises()
      expect(toasts.map((t) => t.kind)).toEqual(['error'])
      expect(wrapper.find('[data-report-panel]').exists()).toBe(true)
      expect(wrapper.find('[data-form-error]').exists()).toBe(false)
    })

    it('JSON mode: bad JSON is shown inline and nothing is sent', async () => {
      await openForm()
      await wrapper.find('[data-mode="json"]').trigger('click')
      await wrapper.find('[data-json]').setValue('{oops')
      await wrapper.find('[data-report-panel] form').trigger('submit')
      await flushPromises()
      expect(wrapper.find('[data-form-error]').text()).toContain('JSON 格式不对')
      expect(mocks.postInventory).not.toHaveBeenCalled()
      expect(wrapper.find('.dlg').exists()).toBe(false)
    })

    it('JSON mode starts from what the form says', async () => {
      await openForm()
      await wrapper.find('#inv-cluster').setValue('c9')
      await wrapper.find('[data-with="storage"]').setValue(true)
      await wrapper.find('[data-storage-total]').setValue('50')
      await wrapper.find('[data-storage-free]').setValue('20')
      await wrapper.find('[data-mode="json"]').trigger('click')
      const parsed = JSON.parse(wrapper.find('[data-json]').element.value)
      expect(parsed.cluster_ref).toBe('c9')
      expect(parsed.storage[0]).toMatchObject({ capacity_total_gb: 50, capacity_free_gb: 20 })
    })

    it('an empty list is dangerous: the cluster name must be typed to continue', async () => {
      await openForm()
      await wrapper.find('[data-mode="json"]').trigger('click')
      await wrapper.find('[data-json]').setValue('{"cluster_ref":"c1","storage":[]}')
      await wrapper.find('[data-report-panel] form').trigger('submit')
      await flushPromises()
      expect(wrapper.find('.dlg').text()).toContain('空列表')
      expect(confirmBtn().attributes('disabled')).toBeDefined()
      await wrapper.find('.dlg input').setValue('c1')
      expect(confirmBtn().attributes('disabled')).toBeUndefined()
      await confirmBtn().trigger('click')
      await flushPromises()
      expect(mocks.postInventory).toHaveBeenCalledWith({ cluster_ref: 'c1', storage: [] })
    })
  })
})

describe('Compute pools page: where the capacity comes from', () => {
  const pools = () => ({
    node_ready: true,
    items: [
      { id: 1, name: 'reported-pool', cluster_ref: 'c1', gpu_type: 'A100', capacity: 8, used: 2, available: 6, idle_ttl_sec: 0, status: 'active', node_ready: true, reported: true, reported_at: '2026-11-12T06:00:00Z' },
      { id: 2, name: 'manual-pool', cluster_ref: 'c1', gpu_type: 'H100', capacity: 4, used: 0, available: 4, idle_ttl_sec: 0, status: 'active', node_ready: true, reported: false },
    ],
  })
  beforeEach(() => {
    platform(['compute.pool.read', 'compute.pool.write'])
    mocks.listComputePools = vi.fn(async () => pools())
    mocks.updateComputePool = vi.fn(async () => ({}))
  })
  const card = (name) => wrapper.findAll('.account-card').find((c) => c.text().includes(name))

  it('labels the source of every pool', async () => {
    await mountPage(ComputePools)
    expect(card('reported-pool').find('[data-capacity-source] .badge').text()).toBe('上报')
    expect(card('reported-pool').find('[data-capacity-source]').text()).toContain('最近一次上报')
    expect(card('manual-pool').find('[data-capacity-source] .badge').text()).toBe('手工')
    expect(card('manual-pool').find('[data-capacity-source]').text()).not.toContain('最近一次上报')
  })

  it('a reported pool has its capacity input greyed out, with the reason', async () => {
    await mountPage(ComputePools)
    await card('reported-pool').findAll('button').find((b) => b.text() === '编辑').trigger('click')
    const input = wrapper.find('[data-capacity]')
    expect(input.attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-capacity-note]').text()).toContain('由上报覆盖')
    // saving (another field changed, and the change is confirmed) keeps the capacity the pool already has
    await wrapper.find('[data-pool-name]').setValue('reported-pool-2')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    await wrapper.find('.dlg-actions button.btn:not(.secondary)').trigger('click')
    await flushPromises()
    expect(mocks.updateComputePool).toHaveBeenCalledTimes(1)
    expect(mocks.updateComputePool.mock.calls[0][1].capacity).toBe(8)
  })

  it('moving the pool to an unreported model makes the capacity editable again', async () => {
    await mountPage(ComputePools)
    await card('reported-pool').findAll('button').find((b) => b.text() === '编辑').trigger('click')
    expect(wrapper.find('[data-capacity]').attributes('disabled')).toBeDefined()
    const type = wrapper.find('[data-pool-model]')
    await type.setValue('H100')
    expect(wrapper.find('[data-capacity]').attributes('disabled')).toBeUndefined()
    expect(wrapper.find('[data-capacity-note]').exists()).toBe(false)
    await type.setValue(' a100 ')
    expect(wrapper.find('[data-capacity]').attributes('disabled')).toBeDefined()
  })

  it('a manual pool and a new pool keep an editable capacity', async () => {
    await mountPage(ComputePools)
    await card('manual-pool').findAll('button').find((b) => b.text() === '编辑').trigger('click')
    expect(wrapper.find('[data-capacity]').attributes('disabled')).toBeUndefined()
    await wrapper.findAll('button').find((b) => b.text() === '新建计算池').trigger('click')
    expect(wrapper.find('[data-capacity]').attributes('disabled')).toBeUndefined()
    expect(wrapper.find('[data-capacity-note]').exists()).toBe(false)
  })
})
