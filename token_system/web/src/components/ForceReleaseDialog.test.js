import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

vi.mock('../api', () => ({
  api: {
    previewForceRelease: vi.fn(),
    forceRelease: vi.fn(),
  },
}))

import { api } from '../api'
import ForceReleaseDialog from './ForceReleaseDialog.vue'

const WHY = '供应商回调丢失，资源长期占用'

function plan(over = {}) {
  return {
    provisioning_id: 'prov-1',
    eligible: true,
    totals: { to_release: 2, already_released: 0, capacity_gb: 500, holds: 2 },
    instances: [
      { instance_id: 'ri-1', resource_type: 'storage', status: 'FAILED', action: 'release', cluster_ref: 'cl-a', inventory_hold: true },
      { instance_id: 'ri-2', resource_type: 'storage', status: 'COMPENSATE', action: 'release', cluster_ref: '', inventory_hold: false },
    ],
    ...over,
  }
}

async function open(target = { kind: 'instance', id: 'ri-1' }, p = plan()) {
  api.previewForceRelease.mockResolvedValue(p)
  const w = mount(ForceReleaseDialog, { props: { target }, attachTo: document.body })
  await flushPromises()
  return w
}

async function fill(w, { reason = WHY, ticket = '', confirm = 'ri-1' } = {}) {
  await w.find('[data-fr-reason]').setValue(reason)
  if (ticket) await w.find('[data-fr-ticket]').setValue(ticket)
  await w.find('[data-fr-confirm]').setValue(confirm)
}

beforeEach(() => {
  vi.clearAllMocks()
  document.body.innerHTML = ''
})

describe('ForceReleaseDialog', () => {
  it('shows the impact once, the no-refund hint once, and keeps submit off until the form is valid', async () => {
    const w = await open()
    expect(api.previewForceRelease).toHaveBeenCalledWith('instance', 'ri-1')
    expect(w.findAll('[data-fr-instance]')).toHaveLength(2)
    expect(w.text().match(/不自动退款/g)).toHaveLength(1)
    const submit = () => w.find('[data-fr-submit]').element.disabled
    expect(submit()).toBe(true)
    await fill(w, { reason: '太短' })
    expect(submit()).toBe(true)
    await fill(w, { confirm: 'ri-9' })
    expect(submit()).toBe(true)
    await fill(w)
    expect(submit()).toBe(false)
    w.unmount()
  })

  it('sends confirm, reason and ticket, then reports done', async () => {
    api.forceRelease.mockResolvedValue({ ok: true, released: ['ri-1', 'ri-2'], notified: true })
    const w = await open()
    await fill(w, { ticket: ' T-77 ' })
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(api.forceRelease).toHaveBeenCalledWith('instance', 'ri-1', { confirm: 'ri-1', reason: WHY, ticket_no: 'T-77' })
    expect(w.emitted('done')).toHaveLength(1)
    expect(w.emitted('done')[0][0].released).toEqual(['ri-1', 'ri-2'])
    w.unmount()
  })

  it('a job that cannot be released shows why and offers no form', async () => {
    const w = await open({ kind: 'job', id: 'prov-1' }, plan({ eligible: false, blocked_reason: '任务正在运行，不能强制释放' }))
    expect(w.find('[data-fr-blocked]').text()).toContain('任务正在运行')
    expect(w.find('[data-fr-reason]').exists()).toBe(false)
    expect(w.find('[data-fr-submit]').element.disabled).toBe(true)
    w.unmount()
  })

  it('a server refusal stays in the dialog with the request id; a dismissed password box shows nothing', async () => {
    const w = await open()
    await fill(w)
    api.forceRelease.mockRejectedValueOnce(Object.assign(new Error('已被释放'), { status: 409, code: 'JOB_FORCE_RELEASED', request_id: 'req-abc12345' }))
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(w.find('[data-fr-error]').text()).toContain('req-abc12345')
    expect(w.emitted('done')).toBeUndefined()

    api.forceRelease.mockRejectedValueOnce(Object.assign(new Error('cancelled'), { cancelled: true, code: 'REAUTH_REQUIRED' }))
    await w.find('form').trigger('submit')
    await flushPromises()
    expect(w.find('[data-fr-error]').exists()).toBe(false)
    expect(w.emitted('done')).toBeUndefined()
    w.unmount()
  })

  it('cancel closes, and the preview failure is shown instead of the form', async () => {
    const w = await open()
    await w.find('[data-fr-cancel]').trigger('click')
    expect(w.emitted('close')).toHaveLength(1)
    w.unmount()

    api.previewForceRelease.mockRejectedValue(Object.assign(new Error('找不到'), { status: 404, code: 'NOT_FOUND' }))
    const w2 = mount(ForceReleaseDialog, { props: { target: { kind: 'job', id: 'x' } }, attachTo: document.body })
    await flushPromises()
    expect(w2.find('[data-fr-load-error]').exists()).toBe(true)
    expect(w2.find('[data-fr-reason]').exists()).toBe(false)
    w2.unmount()
  })
})
