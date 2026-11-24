import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const calls = []
const mocks = {}
function rec(name, ret) {
  return vi.fn(async (...args) => {
    calls.push([name, JSON.parse(JSON.stringify(args))])
    return typeof ret === 'function' ? ret(...args) : ret
  })
}

vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))
vi.mock('../composables/useConfirm', () => ({
  useConfirm: () => ({ ask: async () => true }),
}))

import { applyIdentity, clearSession } from '../auth'
import PortalShop from './PortalShop.vue'

const sku = (o) => ({
  id: 2, sku_code: 'sto-1', name: 'Disk', resource_type: 'storage', billing_mode: 'subscription',
  bill_unit: 'gb_month', delivery_mode: 'provisioned', status: 'on_sale', audience: 'all',
  delivery_ready: true, deletable: true, spec: { capacity_gb: 100, stock: 5 },
  price: { has_published: true, unit_price: '2', currency: 'CNY' }, bind_hints: [], refs: {}, ...o,
})

let router
beforeEach(async () => {
  mocks.listSKUs = rec('listSKUs', () => ({ items: [sku()] }))
  mocks.listBundles = rec('listBundles', () => ({ items: [] }))
  mocks.listBundleScenarios = rec('listBundleScenarios', () => ({ items: [] }))
  mocks.catalogTargets = rec('catalogTargets', () => ({ models: [], pools: [], inventory_source: 'legacy' }))
  mocks.listTenants = rec('listTenants', () => ({ items: [] }))
  mocks.previewPlan = rec('previewPlan', () => ({ items: [{ sku_code: 'sto-1', name: 'Disk', resource_type: 'storage', billing_mode: 'subscription', quantity: '1', amount: 1 }] }))
  mocks.createOrder = rec('createOrder', () => ({ order_no: 'O-1' }))
  applyIdentity({ user: { id: 2 }, capabilities: ['sku.read', 'order.write'], data_scope: { type: 'tenant', tenant_id: 7 } })
  router = createRouter({
    history: createMemoryHistory(),
    routes: ['/catalog', '/orders'].map((path) => ({ path, component: { template: '<div />' } })),
  })
  await router.push('/catalog?bind_to=gpu-east-1')
  await router.isReady()
})
afterEach(() => {
  clearSession()
  calls.length = 0
})

describe('additional purchase on the customer shop', () => {
  it('keeps the instance id and never shows or sends a cluster name', async () => {
    const w = mount(PortalShop, { global: { plugins: [router] } })
    await flushPromises()
    const banner = w.get('[data-bind-to]').text()
    expect(banner).toContain('gpu-east-1')
    expect(banner).not.toContain('cluster')
    expect(w.text()).not.toContain('cluster-east')
    expect(w.text()).not.toContain('cluster_ref')

    await w.get('button[role="tab"]').trigger('click') // still on bundles; switch via the 单品 tab
    const single = w.findAll('button[role="tab"]').find((b) => b.text().includes('单品'))
    await single.trigger('click')
    await flushPromises()
    const order = w.findAll('button').find((b) => b.text().includes('立即开通'))
    expect(order).toBeTruthy()
    await order.trigger('click')
    await flushPromises()

    expect(w.get('[data-bind-note]').text()).toBe('追加到已有实例 gpu-east-1。不能改到其他位置。')
    const preview = calls.find((c) => c[0] === 'previewPlan')
    const qs = new URLSearchParams(preview[1][0])
    expect(qs.get('bind_to')).toBe('gpu-east-1')
    expect(qs.get('tenant_id')).toBe('7')
    expect(qs.has('cluster_ref')).toBe(false)

    await w.get('.checkout-mask .btn:not(.secondary)').trigger('click')
    await flushPromises()
    const body = calls.find((c) => c[0] === 'createOrder')[1][0]
    expect(body).toEqual({ tenant_id: 7, sku_code: 'sto-1', bind_to: 'gpu-east-1' })
    expect(body.cluster_ref).toBeUndefined()
    w.unmount()
  })
})
