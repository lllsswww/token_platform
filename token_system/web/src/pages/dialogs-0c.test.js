import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => mocks[name](...a) }),
}))

import { applyIdentity, clearSession } from '../auth'
import ConfirmDialog from '../components/ConfirmDialog.vue'
import PromptDialog from '../components/PromptDialog.vue'
import Toast from '../components/Toast.vue'
import { settleConfirm, settleText } from '../composables/useConfirm'
import { clearToasts, toasts } from '../composables/useToast'
import KycReview from './KycReview.vue'
import Orders from './Orders.vue'
import Recharges from './Recharges.vue'
import Bills from './Bills.vue'

// Page + the real global dialogs, the way App.vue mounts them.
function host(Page) {
  return defineComponent({
    render: () => h('div', [h(Page), h(ConfirmDialog), h(PromptDialog), h(Toast)]),
  })
}

let wrapper
function platform(caps) {
  applyIdentity({ user: { id: 1, name: 'ops' }, capabilities: caps, data_scope: { type: 'platform' } })
}
async function mountPage(Page) {
  wrapper = mount(host(Page), { attachTo: document.body, global: { stubs: { 'router-link': true } } })
  await flushPromises()
}
const dialog = () => wrapper.find('.dlg')
const confirmBtn = () => wrapper.find('.dlg-actions button.btn:not(.secondary)')
const cancelBtn = () => wrapper.find('.dlg-actions button.secondary')
async function clickButton(text) {
  const btn = wrapper.findAll('button').find((b) => b.text().trim() === text)
  expect(btn, `button "${text}"`).toBeTruthy()
  await btn.trigger('click')
  await flushPromises()
}
async function typeInto(selector, value) {
  await wrapper.find(selector).setValue(value)
  await flushPromises()
}

beforeEach(() => {
  clearToasts()
  for (const k of Object.keys(mocks)) delete mocks[k]
})
afterEach(() => {
  settleConfirm(false)
  settleText(false)
  wrapper?.unmount()
  wrapper = null
  clearSession()
})

describe('KycReview', () => {
  const row = { id: 7, tenant_id: 3, subject: 'enterprise', company_name: 'ACME', id_number_mask: '91***', verify_method: 'manual', status: 'submitted' }
  beforeEach(() => {
    platform(['kyc.review'])
    mocks.getKYC = vi.fn(async () => ({ items: [row] }))
    mocks.reviewKYC = vi.fn(async () => ({}))
  })

  it('cancelling the reject prompt never sends the rejection', async () => {
    await mountPage(KycReview)
    await clickButton('驳回')
    expect(wrapper.find('.dlg label').text()).toContain('驳回原因')
    await typeInto('textarea', '材料不清晰')
    await cancelBtn().trigger('click')
    await flushPromises()
    expect(mocks.reviewKYC).toHaveBeenCalledTimes(0)
    expect(dialog().exists()).toBe(false)
  })

  it('Esc and an empty reason also send nothing', async () => {
    await mountPage(KycReview)
    await clickButton('驳回')
    expect(confirmBtn().attributes('disabled')).toBeDefined()
    await wrapper.find('.dlg-mask').trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(mocks.reviewKYC).toHaveBeenCalledTimes(0)
  })

  it('the confirm button needs at least 2 characters; the reason sent is exactly what was typed', async () => {
    await mountPage(KycReview)
    await clickButton('驳回')
    await typeInto('textarea', '  ')
    expect(confirmBtn().attributes('disabled')).toBeDefined()
    await typeInto('textarea', '一')
    expect(confirmBtn().attributes('disabled')).toBeDefined()
    await typeInto('textarea', '  材料不清晰  ')
    expect(confirmBtn().attributes('disabled')).toBeUndefined()
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(mocks.reviewKYC).toHaveBeenCalledTimes(1)
    expect(mocks.reviewKYC).toHaveBeenCalledWith(7, { decision: 'reject', reason: '材料不清晰' })
    expect(toasts.map((t) => t.kind)).toEqual(['success'])
  })

  it('the stray fallback reason "rejected" is gone', async () => {
    await mountPage(KycReview)
    await clickButton('驳回')
    await wrapper.find('.dlg-mask').trigger('keydown', { key: 'Escape' })
    await flushPromises()
    expect(JSON.stringify(mocks.reviewKYC.mock.calls)).not.toContain('rejected')
  })

  it('approve is a single click: no dialog, the request goes out straight away', async () => {
    await mountPage(KycReview)
    await clickButton('通过')
    expect(dialog().exists()).toBe(false)
    expect(mocks.reviewKYC).toHaveBeenCalledTimes(1)
    expect(mocks.reviewKYC).toHaveBeenCalledWith(7, { decision: 'approve', reason: '' })
  })

  it('a failed review is a toast with the request id, not a banner', async () => {
    mocks.reviewKYC = vi.fn(async () => { throw Object.assign(new Error('boom'), { code: 'INTERNAL_ERROR', request_id: 'req-abcdef12' }) })
    await mountPage(KycReview)
    await clickButton('通过')
    await flushPromises()
    expect(toasts).toHaveLength(1)
    expect(toasts[0]).toMatchObject({ kind: 'error', requestId: 'req-abcdef12' })
    expect(wrapper.find('.alert.err').exists()).toBe(false)
  })
})

// Shared checks for the three money pages: every destructive or amount action
// is gated by ConfirmDialog that shows the object number and the amount, a
// cancelled step-up leaves no trace, and a real failure becomes a toast.
async function expectNoTrace(btnText) {
  expect(wrapper.find('.alert.err').exists()).toBe(false)
  expect(toasts).toHaveLength(0)
  const btn = wrapper.findAll('button').find((b) => b.text().trim() === btnText)
  expect(btn.attributes('disabled')).toBeUndefined()
}
const cancelledStepUp = () =>
  vi.fn(async () => { throw Object.assign(new Error('此操作需要重新输入登录密码确认身份'), { code: 'REAUTH_REQUIRED', status: 403, cancelled: true }) })
const failing = () =>
  vi.fn(async () => { throw Object.assign(new Error('boom'), { code: 'INTERNAL_ERROR', status: 500, request_id: 'req-12345678' }) })

describe('Orders', () => {
  const created = { order_no: 'O-1001', tenant_id: 2, status: 'created', total_amount: '12.5', items: [{ sku_code: 'gpu-1', quantity: 1, amount: '12.5' }], timeline: [] }
  const refundable = {
    order_no: 'O-2002', tenant_id: 2, status: 'paid', total_amount: '30', items: [{ sku_code: 'BALANCE', quantity: 1, amount: '30' }], timeline: [],
    payments: [{ status: 'PAID', refund_status: '' }],
  }
  beforeEach(() => {
    platform(['order.write', 'payment.settle', 'payment.refund'])
    mocks.listOrders = vi.fn(async () => ({ items: [created, refundable] }))
    mocks.closeOrder = vi.fn(async () => ({}))
    mocks.confirmOrder = vi.fn(async () => ({ status: 'paid' }))
    mocks.refundOrder = vi.fn(async () => ({}))
  })

  it('close: danger level, shows number and amount, must type the number, cancel sends nothing', async () => {
    await mountPage(Orders)
    await clickButton('关闭')
    expect(dialog().classes()).toContain('dlg-danger')
    expect(dialog().text()).toContain('O-1001')
    expect(dialog().text()).toContain('12.5000')
    expect(confirmBtn().attributes('disabled')).toBeDefined()
    await typeInto('#dlg-typed', 'O-1001')
    expect(confirmBtn().attributes('disabled')).toBeUndefined()
    await cancelBtn().trigger('click')
    await flushPromises()
    expect(mocks.closeOrder).toHaveBeenCalledTimes(0)
    await clickButton('关闭')
    await typeInto('#dlg-typed', 'O-1001')
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(mocks.closeOrder).toHaveBeenCalledWith('O-1001', { reason: 'closed_by_operator' })
  })

  it('confirm payment (补单): caution level with number and amount', async () => {
    await mountPage(Orders)
    await clickButton('补单')
    expect(dialog().classes()).toContain('dlg-caution')
    expect(dialog().text()).toContain('O-1001')
    expect(dialog().text()).toContain('12.5000')
    expect(mocks.confirmOrder).toHaveBeenCalledTimes(0)
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(mocks.confirmOrder).toHaveBeenCalledWith('O-1001')
    expect(toasts[0].kind).toBe('success')
  })

  it('refund: danger level, number and amount, must type the number', async () => {
    await mountPage(Orders)
    await clickButton('退款')
    expect(dialog().classes()).toContain('dlg-danger')
    expect(dialog().text()).toContain('O-2002')
    expect(dialog().text()).toContain('30.0000')
    await cancelBtn().trigger('click')
    await flushPromises()
    expect(mocks.refundOrder).toHaveBeenCalledTimes(0)
  })

  it.each([
    ['补单', 'confirmOrder', null],
    ['关闭', 'closeOrder', 'O-1001'],
  ])('cancelled step-up on %s leaves no banner, no toast, button usable', async (label, apiName, typed) => {
    mocks[apiName] = cancelledStepUp()
    await mountPage(Orders)
    await clickButton(label)
    if (typed) await typeInto('#dlg-typed', typed)
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(mocks[apiName]).toHaveBeenCalledTimes(1)
    await expectNoTrace(label)
  })

  it('a real failure is a toast carrying the request id', async () => {
    mocks.confirmOrder = failing()
    await mountPage(Orders)
    await clickButton('补单')
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(toasts).toHaveLength(1)
    expect(toasts[0]).toMatchObject({ kind: 'error', requestId: 'req-12345678' })
    expect(wrapper.find('.alert.err').exists()).toBe(false)
  })
})

describe('Recharges', () => {
  const waiting = { recharge_no: 'R-3001', tenant_id: 2, amount: '100', currency: 'CNY', status: 'created', payment: { payment_no: 'P-1', psp: 'wechat' } }
  const done = { recharge_no: 'R-3002', tenant_id: 2, amount: '50', currency: 'CNY', status: 'confirmed', payment: { payment_no: 'P-2', psp: 'wechat', status: 'PAID', refund_status: '' } }
  beforeEach(() => {
    platform(['payment.settle', 'payment.refund'])
    mocks.listRecharges = vi.fn(async () => ({ items: [waiting, done] }))
    mocks.confirmRecharge = vi.fn(async () => ({ status: 'confirmed' }))
    mocks.refundPayment = vi.fn(async () => ({}))
  })

  it('confirm: caution with number and amount; cancel sends nothing', async () => {
    await mountPage(Recharges)
    await clickButton('补单')
    expect(dialog().classes()).toContain('dlg-caution')
    expect(dialog().text()).toContain('R-3001')
    expect(dialog().text()).toContain('100.0000')
    await cancelBtn().trigger('click')
    await flushPromises()
    expect(mocks.confirmRecharge).toHaveBeenCalledTimes(0)
    await clickButton('补单')
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(mocks.confirmRecharge).toHaveBeenCalledWith('R-3001')
  })

  it('refund: danger, must type the number; pays the right payment', async () => {
    await mountPage(Recharges)
    await clickButton('退款')
    expect(dialog().classes()).toContain('dlg-danger')
    expect(dialog().text()).toContain('R-3002')
    expect(dialog().text()).toContain('50.0000')
    expect(confirmBtn().attributes('disabled')).toBeDefined()
    await typeInto('#dlg-typed', 'R-3002')
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(mocks.refundPayment).toHaveBeenCalledWith('P-2')
  })

  it.each([
    ['补单', 'confirmRecharge', null],
    ['退款', 'refundPayment', 'R-3002'],
  ])('cancelled step-up on %s leaves no banner, no toast, button usable', async (label, apiName, typed) => {
    mocks[apiName] = cancelledStepUp()
    await mountPage(Recharges)
    await clickButton(label)
    if (typed) await typeInto('#dlg-typed', typed)
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(mocks[apiName]).toHaveBeenCalledTimes(1)
    await expectNoTrace(label)
  })

  it('a real failure is a toast carrying the request id', async () => {
    mocks.confirmRecharge = failing()
    await mountPage(Recharges)
    await clickButton('补单')
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(toasts[0]).toMatchObject({ kind: 'error', requestId: 'req-12345678' })
  })
})

describe('Bills', () => {
  const bill = {
    bill_no: 'B-4001', tenant_id: 2, status: 'billed', billing_mode: 'postpay', total_amount: '88', currency: 'CNY',
    billing_cycle: 'monthly', period_label: '2026-10', reconciliation_status: 'matched', invoice_status: 'none',
  }
  beforeEach(() => {
    platform(['bill.write', 'payment.settle'])
    mocks.listBills = vi.fn(async () => ({ items: [bill] }))
    mocks.getBill = vi.fn(async () => ({ ...bill, by_model: [], adjustments: [], recon: {} }))
    mocks.settleBill = vi.fn(async () => ({ status: 'paid' }))
    mocks.markBillPaid = vi.fn(async () => ({ ...bill, status: 'paid' }))
    mocks.adjustBill = vi.fn(async () => ({ ...bill, adjustment_total: '5' }))
  })
  async function openBill() {
    await mountPage(Bills)
    await wrapper.find('.bill-card-head').trigger('click')
    await flushPromises()
  }

  it('补单: caution with bill number and amount', async () => {
    await openBill()
    await clickButton('补单')
    expect(dialog().classes()).toContain('dlg-caution')
    expect(dialog().text()).toContain('B-4001')
    expect(dialog().text()).toContain('金额 88')
    await cancelBtn().trigger('click')
    await flushPromises()
    expect(mocks.settleBill).toHaveBeenCalledTimes(0)
  })

  it('确认已收款: caution with bill number and amount', async () => {
    await openBill()
    await clickButton('确认已收款')
    expect(dialog().classes()).toContain('dlg-caution')
    expect(dialog().text()).toContain('B-4001')
    expect(dialog().text()).toContain('金额 88')
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(mocks.markBillPaid).toHaveBeenCalledWith('B-4001')
  })

  it('red-letter adjustment: danger, shows the number and the amount, must type the bill number', async () => {
    await openBill()
    await wrapper.find('input[placeholder="红字金额"]').setValue('5')
    await wrapper.find('input[placeholder="原因"]').setValue('多收')
    await wrapper.find('.bill-adjust-form').trigger('submit')
    await flushPromises()
    expect(dialog().classes()).toContain('dlg-danger')
    expect(dialog().text()).toContain('B-4001')
    expect(dialog().text()).toContain('5')
    expect(confirmBtn().attributes('disabled')).toBeDefined()
    await cancelBtn().trigger('click')
    await flushPromises()
    expect(mocks.adjustBill).toHaveBeenCalledTimes(0)
    await wrapper.find('.bill-adjust-form').trigger('submit')
    await flushPromises()
    await typeInto('#dlg-typed', 'B-4001')
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(mocks.adjustBill).toHaveBeenCalledWith('B-4001', { amount: '5', reason: '多收' })
  })

  it.each([
    ['补单', 'settleBill', null],
    ['确认已收款', 'markBillPaid', null],
  ])('cancelled step-up on %s leaves no banner, no toast, button usable', async (label, apiName) => {
    mocks[apiName] = cancelledStepUp()
    await openBill()
    await clickButton(label)
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(mocks[apiName]).toHaveBeenCalledTimes(1)
    await expectNoTrace(label)
  })

  it('a real failure is a toast carrying the request id', async () => {
    mocks.markBillPaid = failing()
    await openBill()
    await clickButton('确认已收款')
    await confirmBtn().trigger('click')
    await flushPromises()
    expect(toasts[0]).toMatchObject({ kind: 'error', requestId: 'req-12345678' })
    expect(wrapper.find('.alert.err').exists()).toBe(false)
  })
})
