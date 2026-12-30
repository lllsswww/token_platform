import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const mocks = {}
vi.mock('../api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => (mocks[name] ? mocks[name](...a) : Promise.resolve({})) }),
}))

import App from '../App.vue'
import { applyIdentity, clearSession } from '../auth'
import { registry } from '../ui-registry'
import Kyc from './Kyc.vue'

const Blank = { template: '<div />' }
let w

function identity(caps, roles = ['individual']) {
  applyIdentity({
    user: { id: 7, name: 'li' },
    roles,
    capabilities: caps,
    data_scope: { type: 'tenant', tenant_id: 7 },
  })
}

function view(personalStatus, enterpriseStatus, extra = {}) {
  return {
    status: enterpriseStatus !== 'none' ? enterpriseStatus : personalStatus,
    subject: enterpriseStatus !== 'none' ? 'enterprise' : 'personal',
    personal_status: personalStatus,
    enterprise_status: enterpriseStatus,
    personal: personalStatus === 'none' ? undefined : { status: personalStatus, ...extra.personal },
    enterprise: enterpriseStatus === 'none' ? undefined : { status: enterpriseStatus, ...extra.enterprise },
  }
}

function dialog(label) {
  return document.body.querySelector(`[aria-label="${label}"]`)
}

beforeEach(() => {
  localStorage.clear()
  for (const key of Object.keys(mocks)) delete mocks[key]
  window.requestAnimationFrame = vi.fn(() => 1)
  window.cancelAnimationFrame = vi.fn()
})

afterEach(() => {
  w?.unmount()
  w = null
  clearSession()
  document.body.classList.remove('form-modal-open')
})

async function openKyc() {
  w = mount(Kyc, { attachTo: document.body })
  await flushPromises()
}

describe('kyc page entries', () => {
  it('does not open a form until the user picks an entry', async () => {
    identity(['kyc.read', 'kyc.write'])
    mocks.getKYC = vi.fn(async () => view('none', 'none'))
    await openKyc()
    expect(dialog('个人实名')).toBeNull()
    expect(dialog('企业认证')).toBeNull()
    expect(w.get('[data-kyc-entry="personal"]').text()).toContain('去认证')
    expect(w.get('[data-kyc-entry="enterprise"]').text()).toContain('申请企业管理员')

    await w.get('[data-kyc-entry="personal"] button').trigger('click')
    await flushPromises()
    expect(dialog('个人实名')).toBeTruthy()
    expect(dialog('企业认证')).toBeNull()

    dialog('个人实名').querySelector('[data-modal-close]').click()
    await flushPromises()
    await w.get('[data-kyc-entry="enterprise"] button').trigger('click')
    await flushPromises()
    expect(dialog('企业认证')).toBeTruthy()
    expect(dialog('个人实名')).toBeNull()
  })

  it('offers id types in a dropdown and drops unsaved input when the window closes', async () => {
    identity(['kyc.read', 'kyc.write'])
    mocks.getKYC = vi.fn(async () => view('none', 'none'))
    await openKyc()
    await w.get('[data-kyc-entry="personal"] button').trigger('click')
    await flushPromises()
    const first = dialog('个人实名')
    const select = first.querySelector('select')
    expect([...select.options].map((o) => o.textContent)).toEqual([
      '请选择', '身份证', '护照', '港澳居民来往内地通行证', '台湾居民来往大陆通行证', '外国人永久居留身份证',
    ])
    expect(select.value).toBe('')
    select.value = '护照'
    select.dispatchEvent(new Event('change'))
    const number = first.querySelector('input')
    number.value = 'E12345678'
    number.dispatchEvent(new Event('input', { bubbles: true }))
    await flushPromises()
    first.querySelector('[data-modal-close]').click()
    await flushPromises()
    document.querySelector('[data-guard-discard]').click()
    await flushPromises()
    expect(dialog('个人实名')).toBeNull()
    expect(document.querySelector('[data-draft-dock]')).toBeNull()

    await w.get('[data-kyc-entry="personal"] button').trigger('click')
    await flushPromises()
    const again = dialog('个人实名')
    expect(again.querySelector('select').value).toBe('')
    expect(again.querySelector('input').value).toBe('')
    expect(again.querySelector('[data-draft-note]')).toBeNull()
  })

  it('reopens blank after a draft is saved, and restores only from that draft', async () => {
    identity(['kyc.read', 'kyc.write'])
    mocks.getKYC = vi.fn(async () => view('none', 'none'))
    await openKyc()
    await w.get('[data-kyc-entry="personal"] button').trigger('click')
    await flushPromises()
    const form = dialog('个人实名')
    const select = form.querySelector('select')
    select.value = '身份证'
    select.dispatchEvent(new Event('change'))
    const number = form.querySelector('input')
    number.value = '110101199003078888'
    number.dispatchEvent(new Event('input', { bubbles: true }))
    await flushPromises()
    form.querySelector('[data-modal-close]').click()
    await flushPromises()
    document.querySelector('[data-guard-draft]').click()
    await flushPromises()
    expect(dialog('个人实名')).toBeNull()

    await w.get('[data-kyc-entry="personal"] button').trigger('click')
    await flushPromises()
    const fresh = dialog('个人实名')
    expect(fresh.querySelector('select').value).toBe('')
    expect(fresh.querySelector('input').value).toBe('')
    expect(fresh.querySelector('[data-draft-note]')).toBeNull()
    fresh.querySelector('[data-modal-close]').click()
    await flushPromises()

    const dock = document.querySelector('[data-draft-dock]')
    expect(dock).toBeTruthy()
    dock.querySelector('[data-draft-toggle]').click()
    await flushPromises()
    dock.querySelector('[data-draft-resume]').click()
    await flushPromises()
    const restored = dialog('个人实名')
    expect(restored.querySelector('[data-draft-note]').textContent).toContain('已恢复')
    expect(restored.querySelector('select').value).toBe('身份证')
    expect(restored.querySelector('input').value).toBe('110101199003078888')
  })

  it('keeps the personal entry for an admin who never finished personal kyc', async () => {
    identity(['kyc.read', 'kyc.write'], ['tenant_admin'])
    mocks.getKYC = vi.fn(async () => view('none', 'verified', {
      enterprise: { company_name: '示例公司', id_number_mask: '****ABCD' },
    }))
    await openKyc()
    expect(dialog('个人实名')).toBeNull()
    expect(w.get('[data-kyc-entry="personal"]').text()).toContain('去认证')
    expect(w.get('[data-kyc-entry="enterprise"]').text()).toContain('当前账号已是企业管理员')
    expect(w.get('[data-kyc-entry="enterprise"]').text()).not.toContain('申请企业管理员')
  })

  it('hides both buttons without kyc.write', async () => {
    identity(['kyc.read'])
    mocks.getKYC = vi.fn(async () => view('none', 'rejected', {
      enterprise: { reject_reason: '执照模糊' },
    }))
    await openKyc()
    expect(w.get('[data-kyc-entry="personal"]').find('button').exists()).toBe(false)
    expect(w.get('[data-kyc-entry="enterprise"]').find('button').exists()).toBe(false)
  })

  it('keeps personal in review on the card and still offers enterprise', async () => {
    identity(['kyc.read', 'kyc.write'])
    mocks.getKYC = vi.fn(async () => view('reviewing', 'none'))
    await openKyc()
    expect(w.get('[data-kyc-entry="personal"]').text()).toContain('审核中')
    expect(w.get('[data-kyc-entry="personal"]').text()).toContain('等待审核')
    expect(w.get('[data-kyc-entry="personal"]').find('button').exists()).toBe(false)
    expect(w.get('[data-kyc-entry="enterprise"]').text()).toContain('申请企业管理员')
  })

  it('does not open the payment dialog until the user asks', async () => {
    identity(['kyc.read', 'kyc.write'])
    mocks.getKYC = vi.fn(async () => view('verified', 'reviewing', {
      personal: { id_type: '身份证', id_number_mask: '****1234' },
      enterprise: {
        company_name: '示例公司',
        verify_method: 'corporate_payment',
        payment: { account_name: '示例公司', bank: '工商银行', account_no: '6222', dispatched: true, expected_amount: '' },
      },
    }))
    await openKyc()
    expect(dialog('打款')).toBeNull()
    expect(w.get('[data-kyc-entry="personal"]').find('button').exists()).toBe(false)
    await w.get('[data-kyc-entry="enterprise"] button').trigger('click')
    await flushPromises()
    expect(dialog('打款')).toBeTruthy()
  })
})

describe('kyc nav dot', () => {
  async function boot(caps) {
    const router = createRouter({
      history: createMemoryHistory(),
      routes: registry.map((p) => ({ path: p.path, component: Blank })),
    })
    identity(caps)
    await router.push('/home')
    await router.isReady()
    w = mount(App, { attachTo: document.body, global: { plugins: [router] } })
    await flushPromises()
  }

  it('shows the dot until personal kyc is verified, including while it is in review', async () => {
    mocks.getKYC = vi.fn(async () => view('reviewing', 'verified'))
    await boot(['kyc.read', 'kyc.write'])
    expect(w.find('[data-kyc-dot]').exists()).toBe(true)
  })

  it('keeps the dot when only enterprise kyc passed', async () => {
    mocks.getKYC = vi.fn(async () => view('none', 'verified'))
    await boot(['kyc.read', 'kyc.write'])
    expect(w.find('[data-kyc-dot]').exists()).toBe(true)
  })

  it('drops the dot after personal kyc is verified, whatever enterprise status is', async () => {
    mocks.getKYC = vi.fn(async () => view('verified', 'rejected'))
    await boot(['kyc.read', 'kyc.write'])
    expect(w.find('[data-kyc-dot]').exists()).toBe(false)
  })

  it('does not show or fetch the dot without kyc.write', async () => {
    mocks.getKYC = vi.fn(async () => view('none', 'none'))
    await boot(['kyc.read'])
    expect(w.find('[data-kyc-dot]').exists()).toBe(false)
    expect(mocks.getKYC).not.toHaveBeenCalled()
  })
})
