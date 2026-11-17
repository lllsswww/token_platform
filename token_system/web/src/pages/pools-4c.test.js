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

function host() {
  return defineComponent({ render: () => h('div', [h(ComputePools), h(ConfirmDialog), h(Toast)]) })
}

let wrapper
const RouterLinkStub = { props: ['to'], template: '<a data-link :data-to="JSON.stringify(to)"><slot /></a>' }
async function mountPage() {
  wrapper = mount(host(), { attachTo: document.body, global: { stubs: { 'router-link': RouterLinkStub } } })
  await flushPromises()
}
function identity(caps) {
  applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: caps, data_scope: { type: 'platform' } })
}

const pools = () => ({
  node_ready: true,
  items: [
    { id: 1, name: 'prod-a100', cluster_ref: 'c1', gpu_type: 'A100', capacity: 8, used: 2, available: 6, idle_ttl_sec: 0, status: 'active', node_ready: true, reported: true, reported_at: '2026-11-16T06:00:00Z' },
    { id: 2, name: 'lab-h100', cluster_ref: 'c1', gpu_type: 'H100', capacity: 4, used: 0, available: 4, idle_ttl_sec: 0, status: 'active', node_ready: true, reported: false },
  ],
})
const group = (extra) => ({ cluster_ref: 'c1', node_name: 'n1', model: 'A100', total: 8, idle: 6, allocated: 2, unhealthy: 0, draining: 0, sellable: 6, fresh: true, age_sec: 7, ...extra })
const summary = (groups) => ({ gpu: { groups } })
const skus = () => ({
  items: [
    { id: 1, sku_code: 'gpu-1', resource_type: 'compute', status: 'on_sale', spec: { pool_id: 1 } },
    { id: 2, sku_code: 'gpu-2', resource_type: 'compute', status: 'off_sale', spec: { pool_id: 1 } },
    { id: 3, sku_code: 'sto-1', resource_type: 'storage', status: 'on_sale', spec: {} },
  ],
})

const confirmBtn = () => wrapper.find('.dlg-actions button.btn:not(.secondary)')
const cancelBtn = () => wrapper.find('.dlg-actions button.secondary')
const card = (name) => wrapper.findAll('.account-card').find((c) => c.text().includes(name))
const clickText = async (root, text) => {
  await root.findAll('button').find((b) => b.text() === text).trigger('click')
  await flushPromises()
}

beforeEach(() => {
  clearToasts()
  for (const k of Object.keys(mocks)) delete mocks[k]
  identity(['compute.pool.read', 'compute.pool.write', 'sku.read'])
  mocks.listComputePools = vi.fn(async () => pools())
  mocks.getInventorySummary = vi.fn(async () => summary([group()]))
  mocks.listSKUs = vi.fn(async () => skus())
  mocks.updateComputePool = vi.fn(async () => ({}))
  mocks.createComputePool = vi.fn(async () => ({}))
})
afterEach(() => {
  settleConfirm(false)
  wrapper?.unmount()
  wrapper = null
  clearSession()
})

describe('compute pools: what the cards say', () => {
  it('calls the process card "算力服务在线", not "节点", and does not claim device health', async () => {
    await mountPage()
    const c = wrapper.find('[data-service-card]')
    expect(c.text()).toContain('算力服务在线')
    expect(c.text()).toContain('在线')
    expect(c.text()).toContain('不代表 GPU 设备健康')
    expect(wrapper.text()).not.toContain('节点 Ready')
    expect(wrapper.text()).not.toMatch(/\bReady\b/)
  })

  it('shows the offline state in red', async () => {
    mocks.listComputePools = vi.fn(async () => ({ ...pools(), node_ready: false }))
    await mountPage()
    expect(wrapper.find('[data-service-card]').text()).toContain('离线')
    expect(wrapper.find('[data-service-card] .dot').classes()).toContain('red')
  })

  it('has a GPU health card fed by the report: counts and the age of the last report', async () => {
    await mountPage()
    const c = wrapper.find('[data-gpu-health]')
    expect(c.attributes('data-state')).toBe('ok')
    expect(c.text()).toContain('GPU 设备健康')
    expect(c.text()).toContain('正常')
    const d = c.find('[data-gpu-health-detail]').text()
    expect(d).toContain('空闲 6')
    expect(d).toContain('占用 2')
    expect(d).toContain('异常 0')
    expect(d).toContain('排空 0')
    expect(d).toContain('7 秒前')
  })

  it('turns red with the number of bad cards, and amber text for a stale report', async () => {
    mocks.getInventorySummary = vi.fn(async () => summary([group({ unhealthy: 2, idle: 4 })]))
    await mountPage()
    const bad = wrapper.find('[data-gpu-health]')
    expect(bad.attributes('data-state')).toBe('bad')
    expect(bad.text()).toContain('2 张异常')
    expect(bad.find('.dot').classes()).toContain('red')
    wrapper.unmount()

    mocks.getInventorySummary = vi.fn(async () => summary([group({ fresh: false, age_sec: 900 })]))
    await mountPage()
    expect(wrapper.find('[data-gpu-health]').attributes('data-state')).toBe('warn')
    expect(wrapper.find('[data-gpu-health]').text()).toContain('需关注')
    expect(wrapper.find('[data-gpu-health-detail]').text()).toContain('15 分钟前')
  })

  it('says there is no report instead of "healthy" when nothing reports', async () => {
    mocks.getInventorySummary = vi.fn(async () => summary([]))
    await mountPage()
    const c = wrapper.find('[data-gpu-health]')
    expect(c.attributes('data-state')).toBe('none')
    expect(c.text()).toContain('暂无上报')
    expect(c.text()).not.toContain('正常')
  })

  it('an unreadable report does not break the page, and says it is unknown', async () => {
    mocks.getInventorySummary = vi.fn(async () => { throw Object.assign(new Error('boom'), { status: 500 }) })
    await mountPage()
    expect(wrapper.findAll('.account-card')).toHaveLength(2)
    expect(wrapper.find('.alert.err').exists()).toBe(false)
    expect(wrapper.find('[data-gpu-health]').text()).toContain('未知')
    expect(wrapper.find('[data-gpu-health]').text()).toContain('暂时读不到')
  })

  it('an inventory that is not configured is named as such', async () => {
    mocks.getInventorySummary = vi.fn(async () => { throw Object.assign(new Error('x'), { code: 'INVENTORY_NOT_CONFIGURED' }) })
    await mountPage()
    expect(wrapper.find('[data-gpu-health]').text()).toContain('没有配置库存上报')
  })

  it('a failing pool list is the page error', async () => {
    mocks.listComputePools = vi.fn(async () => { throw new Error('pools down') })
    await mountPage()
    expect(wrapper.find('.alert.err').text()).toContain('pools down')
  })
})

describe('compute pools: the form', () => {
  const openCreate = async () => clickText(wrapper, '新建计算池')

  it('a new pool starts empty: nothing from the old development defaults', async () => {
    await mountPage()
    await openCreate()
    expect(wrapper.find('[data-pool-name]').element.value).toBe('')
    expect(wrapper.find('[data-pool-cluster]').element.value).toBe('')
    expect(wrapper.find('[data-pool-model]').element.value).toBe('')
    expect(wrapper.find('[data-capacity]').element.value).toBe('')
    expect(wrapper.find('form').html()).not.toContain('sim-A100')
    expect(wrapper.find('[data-pool-cluster]').element.value).not.toBe('local')
    // the examples are placeholders only
    expect(wrapper.find('[data-capacity]').attributes('placeholder')).toBe('例如 8')
  })

  it('offers the reported clusters and models, and still allows typing others', async () => {
    mocks.getInventorySummary = vi.fn(async () => summary([group(), group({ model: 'H100' }), group({ cluster_ref: 'c2', model: 'L40' })]))
    await mountPage()
    await openCreate()
    const clusterOpts = wrapper.findAll('#pool-clusters option').map((o) => o.attributes('value'))
    expect(clusterOpts).toEqual(['c1', 'c2'])
    // models follow the cluster that was typed
    await wrapper.find('[data-pool-cluster]').setValue('c2')
    expect(wrapper.findAll('#pool-models option').map((o) => o.attributes('value'))).toEqual(['L40'])
    await wrapper.find('[data-pool-cluster]').setValue('c1')
    expect(wrapper.findAll('#pool-models option').map((o) => o.attributes('value'))).toEqual(['A100', 'H100'])
    // a combo box, not a closed select
    expect(wrapper.find('[data-pool-cluster]').attributes('list')).toBe('pool-clusters')
    await wrapper.find('[data-pool-cluster]').setValue('k8s://brand-new')
    expect(wrapper.find('[data-pool-cluster]').element.value).toBe('k8s://brand-new')
  })

  it('shows a yellow hint when the model is not what the cluster reports, and no hint when it is', async () => {
    await mountPage()
    await openCreate()
    expect(wrapper.find('[data-pool-hint]').exists()).toBe(false)
    await wrapper.find('[data-pool-cluster]').setValue('c1')
    await wrapper.find('[data-pool-model]').setValue('sim-A100')
    const hintEl = wrapper.find('[data-pool-hint]')
    expect(hintEl.exists()).toBe(true)
    expect(hintEl.attributes('data-hint-level')).toBe('warn')
    expect(hintEl.text()).toContain('sim-A100')
    expect(hintEl.text()).toContain('已上报：A100')
    await wrapper.find('[data-pool-model]').setValue('a100')
    expect(wrapper.find('[data-pool-hint]').exists()).toBe(false)
  })

  it('the hint does not block saving; the warning travels with the success message', async () => {
    await mountPage()
    await openCreate()
    await wrapper.find('[data-pool-name]').setValue('mine')
    await wrapper.find('[data-pool-cluster]').setValue('c1')
    await wrapper.find('[data-pool-model]').setValue('sim-A100')
    await wrapper.find('[data-capacity]').setValue('4')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(mocks.createComputePool).toHaveBeenCalledWith({
      name: 'mine', cluster_ref: 'c1', gpu_type: 'sim-A100', capacity: 4, idle_ttl_sec: 0, status: 'active',
    })
    // creating asks nothing
    expect(wrapper.find('.dlg').exists()).toBe(false)
    expect(toasts.some((t) => t.kind === 'success' && t.message.includes('注意') && t.message.includes('sim-A100'))).toBe(true)
  })

  it('no hint at all when the inventory could not be read (no false alarm)', async () => {
    mocks.getInventorySummary = vi.fn(async () => { throw new Error('down') })
    await mountPage()
    await openCreate()
    await wrapper.find('[data-pool-cluster]').setValue('c1')
    await wrapper.find('[data-pool-model]').setValue('whatever')
    expect(wrapper.find('[data-pool-hint]').exists()).toBe(false)
  })
})

describe('compute pools: changing a pool is confirmed', () => {
  const edit = async (name) => {
    await clickText(card(name), '编辑')
  }

  it('shows what changes and what it means, and sends nothing until confirmed', async () => {
    await mountPage()
    await edit('lab-h100')
    await wrapper.find('[data-capacity]').setValue('2')
    await wrapper.find('#pool-status').setValue('maintenance')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(mocks.updateComputePool).not.toHaveBeenCalled()
    const dlg = wrapper.find('.dlg')
    expect(dlg.exists()).toBe(true)
    expect(dlg.text()).toContain('修改计算池')
    expect(dlg.text()).toContain('lab-h100')
    expect(dlg.text()).toContain('卡数容量：4 → 2')
    expect(dlg.text()).toContain('状态：可用 → 维护')
    expect(dlg.text()).toContain('维护中的池不会再被分配')
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(mocks.updateComputePool).toHaveBeenCalledTimes(1)
    expect(mocks.updateComputePool.mock.calls[0][0]).toBe(2)
    expect(mocks.updateComputePool.mock.calls[0][1]).toMatchObject({ capacity: 2, status: 'maintenance' })
    expect(toasts.some((t) => t.kind === 'success')).toBe(true)
    expect(wrapper.find('form.inset-form').exists()).toBe(false)
    // the list was read again
    expect(mocks.listComputePools).toHaveBeenCalledTimes(2)
  })

  it('cancelling the confirm sends nothing and keeps the form open', async () => {
    await mountPage()
    await edit('lab-h100')
    await wrapper.find('[data-capacity]').setValue('2')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    await cancelBtn().trigger('click')
    await flushPromises()
    expect(mocks.updateComputePool).not.toHaveBeenCalled()
    expect(wrapper.find('form.inset-form').exists()).toBe(true)
    expect(wrapper.find('[data-capacity]').element.value).toBe('2')
  })

  it('warns when the new capacity is below what is in use', async () => {
    await mountPage()
    await edit('prod-a100') // reported: capacity locked, so change the TTL and the model... use another pool
    await wrapper.find('[data-pool-cluster]').setValue('other-cluster') // unlocks the capacity
    await wrapper.find('[data-capacity]').setValue('1')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(wrapper.find('.dlg').text()).toContain('低于已占用的 2 张')
    expect(wrapper.find('.dlg').text()).toContain('集群或型号变了')
  })

  it('saving without any change sends nothing and says so', async () => {
    await mountPage()
    await edit('lab-h100')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(mocks.updateComputePool).not.toHaveBeenCalled()
    expect(wrapper.find('.dlg').exists()).toBe(false)
    expect(toasts.some((t) => t.kind === 'info' && t.message.includes('没有改动'))).toBe(true)
    expect(wrapper.find('form.inset-form').exists()).toBe(false)
  })

  it('a failed save is a Toast with the request id and keeps the form', async () => {
    mocks.updateComputePool = vi.fn(async () => { throw Object.assign(new Error('no way'), { request_id: 'req-12345678' }) })
    await mountPage()
    await edit('lab-h100')
    await wrapper.find('[data-capacity]').setValue('3')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(toasts.some((t) => t.kind === 'error' && String(t.message).includes('no way'))).toBe(true)
    expect(wrapper.find('form.inset-form').exists()).toBe(true)
  })
})

describe('compute pools: which SKUs use a pool', () => {
  it('shows the count of SKUs per pool and links to the shelf filtered by that pool', async () => {
    await mountPage()
    const refs = card('prod-a100').find('[data-pool-refs]')
    expect(refs.text()).toContain('被 2 个商品引用')
    expect(refs.text()).toContain('在售 1')
    const link = refs.find('[data-pool-refs-link]')
    // all statuses, or the off-sale one would be missing from the list the count promised
    expect(JSON.parse(link.attributes('data-to'))).toEqual({ path: '/catalog', query: { pool: '1', status: 'all' } })
    expect(card('lab-h100').find('[data-pool-refs]').text()).toContain('没有商品引用这个池')
    expect(card('lab-h100').find('[data-pool-refs-link]').exists()).toBe(false)
  })

  it('shows nothing about references when the account cannot list SKUs', async () => {
    identity(['compute.pool.read', 'compute.pool.write'])
    await mountPage()
    expect(mocks.listSKUs).not.toHaveBeenCalled()
    expect(wrapper.find('[data-pool-refs]').exists()).toBe(false)
  })

  it('shows nothing (not zero) when the SKU list fails', async () => {
    mocks.listSKUs = vi.fn(async () => { throw new Error('skus down') })
    await mountPage()
    expect(wrapper.find('[data-pool-refs]').exists()).toBe(false)
    expect(wrapper.find('.alert.err').exists()).toBe(false)
  })
})
