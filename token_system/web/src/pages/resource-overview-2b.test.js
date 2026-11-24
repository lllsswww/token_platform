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
import Provisioning from './Provisioning.vue'
import ResourceOverview from './ResourceOverview.vue'

let wrapper
function host(Page) {
  return defineComponent({ render: () => h('div', [h(Page), h(ConfirmDialog), h(Toast)]) })
}
function platform(caps) {
  applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: caps, data_scope: { type: 'platform' } })
}
async function mountPage(Page = ResourceOverview) {
  wrapper = mount(host(Page), { attachTo: document.body, global: { stubs: { 'router-link': true } } })
  await flushPromises()
}

const CAPS = ['provisioning.read', 'provisioning.retry', 'resource.force_release']

function inst(id, status, over = {}) {
  return {
    instance_id: id, provisioning_id: `P-${id}`, tenant_id: 9, sku_code: 'gpu-a', sku_name: 'GPU 推理', resource_type: 'compute',
    status, cluster_ref: 'cl-east', created_at: '2026-11-12T10:00:00Z', bindings: [], ...over,
  }
}
function plan(over = {}) {
  return {
    target_type: 'instance', target_id: 'ri-1', provisioning_id: 'P-ri-1', order_id: 'ORD1', tenant_id: 9, job_status: 'FAILED',
    eligible: true, nothing_to_do: false, refund: 'none',
    instances: [{ instance_id: 'ri-1', sku_code: 'gpu-a', resource_type: 'compute', status: 'FAILED', cluster_ref: 'cl-east', action: 'release', inventory_hold: true }],
    totals: { to_release: 1, already_released: 0, gpu_count: 2, capacity_gb: 0, bandwidth_mbps: 0, holds: 1 },
    ...over,
  }
}

let rowsData
beforeEach(() => {
  clearToasts()
  for (const k of Object.keys(mocks)) delete mocks[k]
  rowsData = [inst('ri-1', 'FAILED'), inst('ri-2', 'COMPENSATE'), inst('ri-3', 'RUNNING'), inst('ri-4', 'RELEASED')]
  mocks.listResources = vi.fn(async () => ({ items: rowsData, total: rowsData.length, page: 1, page_size: 20 }))
  mocks.listTenants = vi.fn(async () => ({ items: [{ id: 9, name: 'Acme' }] }))
  mocks.getResource = vi.fn(async (id) => ({ ...rowsData.find((r) => r.instance_id === id), bindings: [{ id: 1, instance_id: id, bind_type: 'storage', bind_instance_id: 'ri-9', status: 'active' }] }))
  mocks.getProvisioning = vi.fn(async (id) => ({ provisioning_id: id, order_id: 'ORD1', status: 'FAILED', retry_count: 1, rollback_reason: 'storage failed', instances: [] }))
  mocks.listResourceSamples = vi.fn(async () => ({ items: [], total: 0, page: 1, page_size: 20 }))
  mocks.previewForceRelease = vi.fn(async () => plan())
  mocks.forceRelease = vi.fn(async () => ({ ok: true, no_op: false, released: ['ri-1'], notified: true, refund: 'none' }))
  mocks.retryProvisioning = vi.fn(async () => ({}))
})
afterEach(() => {
  settleConfirm(false)
  wrapper?.unmount()
  wrapper = null
  clearSession()
})

const lastQuery = () => new URLSearchParams(mocks.listResources.mock.calls.at(-1)[0])
const rows = () => wrapper.findAll('[data-dt-row]')
const rowOf = (id) => rows().find((r) => r.find('[data-ro-id]').text() === id)

describe('resource overview', () => {
  it('lists the abnormal rows first and shows cluster, tenant and status', async () => {
    platform([...CAPS, 'tenant.read'])
    await mountPage()
    const q = lastQuery()
    expect(q.get('status')).toBe('FAILED,COMPENSATE')
    expect(q.get('page_size')).toBe('20')
    expect(rows()).toHaveLength(4) // what the server returned; the mock does not filter
    const first = rowOf('ri-1')
    expect(first.text()).toContain('Acme')
    expect(first.text()).toContain('cl-east')
    expect(first.find('[data-ro-badge]').text()).toBe('失败')
  })

  it('puts retry and force release on abnormal rows only', async () => {
    platform(CAPS)
    await mountPage()
    for (const id of ['ri-1', 'ri-2']) {
      expect(rowOf(id).find('[data-ro-retry]').exists()).toBe(true)
      expect(rowOf(id).find('[data-ro-force]').exists()).toBe(true)
    }
    for (const id of ['ri-3', 'ri-4']) {
      expect(rowOf(id).find('[data-ro-retry]').exists()).toBe(false)
      expect(rowOf(id).find('[data-ro-force]').exists()).toBe(false)
    }
  })

  it('has no force release button without its capability, and no retry without its own', async () => {
    platform(['provisioning.read', 'provisioning.retry'])
    await mountPage()
    expect(wrapper.find('[data-ro-force]').exists()).toBe(false)
    expect(wrapper.find('[data-ro-retry]').exists()).toBe(true)
    wrapper.unmount()
    platform(['provisioning.read', 'resource.force_release'])
    await mountPage()
    expect(wrapper.find('[data-ro-force]').exists()).toBe(true)
    expect(wrapper.find('[data-ro-retry]').exists()).toBe(false)
  })

  it('sends sku, cluster and status filters to the server and goes back to page 1', async () => {
    platform(CAPS)
    await mountPage()
    await wrapper.find('[data-ro-sku]').setValue('gpu-a')
    await wrapper.find('[data-ro-cluster]').setValue('cl-east')
    await wrapper.find('[data-ro-status]').setValue('all')
    await flushPromises()
    await wrapper.find('[data-ro-filters]').trigger('submit')
    await flushPromises()
    const q = lastQuery()
    expect(q.get('sku_code')).toBe('gpu-a')
    expect(q.get('cluster')).toBe('cl-east')
    expect(q.has('status')).toBe(false)
    expect(q.get('page')).toBe('1')
  })

  it('opens a drawer with bindings, the job, the order and the target id', async () => {
    platform(CAPS)
    await mountPage()
    await rowOf('ri-1').find('[data-ro-open]').trigger('click')
    await flushPromises()
    const drawer = wrapper.find('[data-ro-drawer]')
    expect(drawer.exists()).toBe(true)
    expect(drawer.find('[data-ro-target]').text()).toBe('ri-1')
    expect(drawer.find('[data-ro-bindings]').text()).toContain('ri-9')
    expect(drawer.find('[data-ro-order]').text()).toBe('ORD1')
    expect(drawer.find('[data-ro-reason]').text()).toBe('storage failed')
    expect(drawer.find('[data-ro-detail-force]').exists()).toBe(true)
    expect(drawer.find('[data-ro-samples-empty]').text()).toBe('还没有计量样本。')
    expect(mocks.listResourceSamples).toHaveBeenCalledWith('ri-1', 'page=1&page_size=20')
    await drawer.find('[data-ro-close]').trigger('click')
    expect(wrapper.find('[data-ro-drawer]').exists()).toBe(false)
  })

  it('lists recent samples and shows an empty state without an error', async () => {
    platform(CAPS)
    mocks.listResourceSamples = vi.fn(async (id) => {
      if (id === 'ri-3') return { items: [], total: 0, page: 1, page_size: 20 }
      return {
        items: [{
          request_id: 'compute:ri-1:1',
          at: '2026-11-18T02:00:00Z',
          sample_from: '2026-11-18T01:59:00Z',
          sample_to: '2026-11-18T02:00:00Z',
          usage: '120',
          usage_unit: 'gpu_second',
          cost_source: 'sku',
          cost_source_ref: 'gpu-a',
        }],
        total: 3,
        page: 1,
        page_size: 20,
      }
    })
    await mountPage()
    await rowOf('ri-1').find('[data-ro-open]').trigger('click')
    await flushPromises()
    const drawer = wrapper.find('[data-ro-drawer]')
    expect(drawer.find('[data-ro-samples-empty]').exists()).toBe(false)
    expect(drawer.find('[data-ro-samples-error]').exists()).toBe(false)
    expect(drawer.find('[data-ro-sample-usage]').text()).toBe('120 GPU·秒')
    expect(drawer.find('[data-ro-sample-source]').text()).toBe('商品价 · gpu-a')
    expect(drawer.find('[data-ro-samples-more]').text()).toContain('共 3 条')
    await drawer.find('[data-ro-samples-more-btn]').trigger('click')
    await flushPromises()
    expect(mocks.listResourceSamples).toHaveBeenLastCalledWith('ri-1', 'page=2&page_size=20')
    await drawer.find('[data-ro-close]').trigger('click')
    await flushPromises()
    await rowOf('ri-3').find('[data-ro-open]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-ro-samples-empty]').text()).toBe('还没有计量样本。')
    expect(wrapper.find('[data-ro-samples-error]').exists()).toBe(false)
  })

  it('keeps the rest of the drawer when the sample request fails', async () => {
    platform(CAPS)
    mocks.listResourceSamples = vi.fn(async () => { throw new Error('计量样本暂时不可用') })
    await mountPage()
    await rowOf('ri-1').find('[data-ro-open]').trigger('click')
    await flushPromises()
    const drawer = wrapper.find('[data-ro-drawer]')
    expect(drawer.find('[data-ro-detail-id]').text()).toBe('ri-1')
    expect(drawer.find('[data-ro-samples-error]').text()).toBe('计量样本暂时不可用')
    expect(drawer.find('[data-ro-samples-empty]').exists()).toBe(false)
  })

  it('retries after a confirmation', async () => {
    platform(CAPS)
    await mountPage()
    await rowOf('ri-1').find('[data-ro-retry]').trigger('click')
    await flushPromises()
    expect(mocks.retryProvisioning).not.toHaveBeenCalled()
    settleConfirm(true)
    await flushPromises()
    expect(mocks.retryProvisioning).toHaveBeenCalledWith('P-ri-1')
    expect(mocks.listResources.mock.calls.length).toBeGreaterThan(1)
  })
})

describe('force release dialog', () => {
  async function openDialog() {
    platform(CAPS)
    await mountPage()
    await rowOf('ri-1').find('[data-ro-force]').trigger('click')
    await flushPromises()
    return wrapper.find('[data-force-release]')
  }
  const REASON = '供应商回调丢失，资源长期占用'

  it('shows the impact summary, the no-refund hint and keeps submit off until the form is complete', async () => {
    const dlg = await openDialog()
    expect(mocks.previewForceRelease).toHaveBeenCalledWith('instance', 'ri-1')
    expect(dlg.find('[data-fr-target]').text()).toBe('ri-1')
    expect(dlg.find('[data-fr-instances]').text()).toContain('ri-1')
    expect(dlg.find('[data-fr-impact]').text()).toContain('2 张 GPU')
    expect(dlg.find('[data-fr-impact]').text()).toContain('1 条库存占用')
    expect(dlg.find('[data-fr-refund]').text()).toContain('不自动退款')
    const submit = () => dlg.find('[data-fr-submit]').attributes('disabled') !== undefined
    expect(submit()).toBe(true)
    await dlg.find('[data-fr-reason]').setValue('太短')
    await dlg.find('[data-fr-confirm]').setValue('ri-1')
    expect(submit()).toBe(true)
    await dlg.find('[data-fr-reason]').setValue(REASON)
    expect(submit()).toBe(false)
    await dlg.find('[data-fr-confirm]').setValue('ri-2')
    expect(submit()).toBe(true)
  })

  it('sends reason, ticket and the typed id, then refreshes the list and says nothing is refunded', async () => {
    const dlg = await openDialog()
    const calls = mocks.listResources.mock.calls.length
    await dlg.find('[data-fr-reason]').setValue(REASON)
    await dlg.find('[data-fr-ticket]').setValue('T-2002')
    await dlg.find('[data-fr-confirm]').setValue('ri-1')
    await dlg.find('form').trigger('submit')
    await flushPromises()
    expect(mocks.forceRelease).toHaveBeenCalledWith('instance', 'ri-1', { confirm: 'ri-1', reason: REASON, ticket_no: 'T-2002' })
    expect(wrapper.find('[data-force-release]').exists()).toBe(false)
    expect(mocks.listResources.mock.calls.length).toBeGreaterThan(calls)
    const text = toasts.map((t) => t.message).join('\n')
    expect(text).toContain('已强制释放 1 个实例')
    expect(text).toContain('红字')
  })

  it('refuses a job that may not be force-released and shows the server reason', async () => {
    mocks.previewForceRelease = vi.fn(async () => plan({ eligible: false, blocked_code: 'FORCE_RELEASE_NOT_ALLOWED', blocked_reason: '该任务已开通成功（ACTIVE），不能强制释放。' }))
    const dlg = await openDialog()
    expect(dlg.find('[data-fr-blocked]').text()).toContain('ACTIVE')
    expect(dlg.find('[data-fr-reason]').exists()).toBe(false)
    expect(dlg.find('[data-fr-submit]').attributes('disabled')).toBeDefined()
  })

  it('keeps the dialog open and shows the error when the release fails', async () => {
    mocks.forceRelease = vi.fn(async () => {
      const e = new Error('无法释放 ri-1（GPU），底层资源释放失败；任务和资源状态保持不变，修复后可再次强制释放')
      e.code = 'FORCE_RELEASE_PROVIDER_FAILED'
      e.request_id = 'req-77'
      throw e
    })
    const dlg = await openDialog()
    await dlg.find('[data-fr-reason]').setValue(REASON)
    await dlg.find('[data-fr-confirm]').setValue('ri-1')
    await dlg.find('form').trigger('submit')
    await flushPromises()
    const shown = wrapper.find('[data-fr-error]')
    expect(shown.exists()).toBe(true)
    expect(shown.text()).toContain('底层资源释放失败')
    expect(shown.text()).toContain('req-77')
    expect(wrapper.find('[data-force-release]').exists()).toBe(true)
    expect(wrapper.find('[data-fr-submit]').attributes('disabled')).toBeUndefined() // can be tried again
  })

  it('stays quiet when the password dialog is dismissed', async () => {
    mocks.forceRelease = vi.fn(async () => {
      const e = new Error('此操作需要重新输入登录密码确认身份')
      e.code = 'REAUTH_REQUIRED'
      e.cancelled = true
      throw e
    })
    const dlg = await openDialog()
    await dlg.find('[data-fr-reason]').setValue(REASON)
    await dlg.find('[data-fr-confirm]').setValue('ri-1')
    await dlg.find('form').trigger('submit')
    await flushPromises()
    expect(wrapper.find('[data-fr-error]').exists()).toBe(false)
    expect(wrapper.find('[data-force-release]').exists()).toBe(true)
  })

  it('reports a repeated call as nothing done', async () => {
    mocks.forceRelease = vi.fn(async () => ({ ok: true, no_op: true, released: [], notified: true }))
    const dlg = await openDialog()
    await dlg.find('[data-fr-reason]').setValue(REASON)
    await dlg.find('[data-fr-confirm]').setValue('ri-1')
    await dlg.find('form').trigger('submit')
    await flushPromises()
    expect(toasts.map((t) => t.message).join('\n')).toContain('之前已经强制释放过了')
  })
})

describe('provisioning page', () => {
  function job(id, status, instances = [{ instance_id: `i-${id}`, status: 'FAILED' }]) {
    return { provisioning_id: id, order_id: `O-${id}`, tenant_id: 9, status, retry_count: 0, plan: [], instances, updated_at: '2026-11-12T10:00:00Z', created_at: '2026-11-12T10:00:00Z' }
  }
  beforeEach(() => {
    const items = [job('PA', 'ACTIVE', [{ instance_id: 'i-a', status: 'RUNNING' }]), job('PF', 'FAILED'), job('PR', 'ROLLED_BACK', [{ instance_id: 'i-r', status: 'RELEASED' }]), job('PP', 'PARTIAL')]
    mocks.listProvisioning = vi.fn(async () => ({ items, total: items.length, page: 1, page_size: 20 }))
    mocks.provisioningStats = vi.fn(async () => ({ total: 4, by_status: { ACTIVE: 1, FAILED: 1, ROLLED_BACK: 1, PARTIAL: 1 } }))
    mocks.getProvisioning = vi.fn(async (id) => items.find((j) => j.provisioning_id === id))
  })
  const row = (id) => wrapper.find(`[data-job="${id}"]`)

  it('offers force release on failed and partial jobs of a platform session with the capability', async () => {
    platform([...CAPS, 'tenant.read'])
    await mountPage(Provisioning)
    expect(row('PF').find('[data-force-release]').exists()).toBe(true)
    expect(row('PP').find('[data-force-release]').exists()).toBe(true)
    expect(row('PA').find('[data-force-release]').exists()).toBe(false)
    expect(row('PR').find('[data-force-release]').exists()).toBe(false)
    await row('PF').find('[data-force-release]').trigger('click')
    await flushPromises()
    expect(mocks.previewForceRelease).toHaveBeenCalledWith('job', 'PF')
    expect(wrapper.find('[data-fr-target]').text()).toBe('PF')
  })

  it('has no button without the capability', async () => {
    platform(['provisioning.read', 'provisioning.retry'])
    await mountPage(Provisioning)
    expect(wrapper.find('[data-force-release]').exists()).toBe(false)
  })

  it('has no button for a tenant session even if the capability were present', async () => {
    applyIdentity({ user: { id: 2, name: 'acme' }, capabilities: ['provisioning.read', 'resource.force_release'], data_scope: { type: 'tenant', tenant_id: 9 } })
    await mountPage(Provisioning)
    expect(wrapper.find('[data-force-release]').exists()).toBe(false)
  })
})
