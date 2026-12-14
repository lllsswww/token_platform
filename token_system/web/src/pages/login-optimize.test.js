import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

vi.mock('../api', () => ({
  api: {
    authMethods: vi.fn(),
    login: vi.fn(),
    register: vi.fn(),
    resetPassword: vi.fn(),
    forgotPassword: vi.fn(),
    sendLoginCode: vi.fn(),
    phoneStatus: vi.fn(),
    getKYC: vi.fn(),
    myLoginLog: vi.fn(),
    listLoginLog: vi.fn(),
  },
}))

import { api } from '../api'
import { applyIdentity, session } from '../auth'
import Login from './Login.vue'
import LoginLogPanel from '../components/LoginLogPanel.vue'

const Blank = { template: '<div />' }

async function openLogin(fullPath) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/login', component: Login, meta: { public: true, login: 'console' } },
      { path: '/portal/login', component: Login, meta: { public: true, login: 'portal' } },
      { path: '/home', component: Blank },
    ],
  })
  await router.push(fullPath)
  await router.isReady()
  const wrapper = mount(Login, { global: { plugins: [router] } })
  await flushPromises()
  return { router, wrapper }
}

beforeEach(() => {
  vi.clearAllMocks()
  applyIdentity(null)
  session.loaded = true
  api.authMethods.mockResolvedValue({ local_enabled: true, items: [] })
})

describe('sign-up agreement (R5)', () => {
  it('no checkbox while the agreement is off', async () => {
    const { wrapper } = await openLogin('/portal/login?view=register')
    expect(wrapper.find('#reg-agree').exists()).toBe(false)
  })

  it('shows the version and blocks submit until ticked', async () => {
    api.authMethods.mockResolvedValue({ local_enabled: true, items: [], agreement: { version: 'v2', url: 'https://x.test/terms' } })
    const { wrapper } = await openLogin('/portal/login?view=register')
    expect(wrapper.find('#reg-agree').exists()).toBe(true)
    expect(wrapper.text()).toContain('v2')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(api.register).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('请先阅读并同意用户协议')
  })
})

describe('typed secrets do not follow the user to another view', () => {
  it('a sign-up password is gone from the login box after "去登录"', async () => {
    const { wrapper, router } = await openLogin('/portal/login?view=register&phone=18169909671')
    const boxes = wrapper.findAll('input[type="password"]')
    expect(boxes.length).toBeGreaterThanOrEqual(2)
    for (const b of boxes) await b.setValue('secret1')
    const back = wrapper.findAll('button.auth-link').find((b) => b.text().includes('去登录'))
    await back.trigger('click')
    await flushPromises()
    await router.push('/portal/login?view=password&phone=18169909671')
    await flushPromises()
    const box = wrapper.find('input[type="password"]')
    expect(box.exists()).toBe(true)
    expect(box.element.value).toBe('')
  })

  it('the typed password is cleared when going back to change the phone', async () => {
    const { wrapper, router } = await openLogin('/portal/login?view=password&phone=18169909679')
    await wrapper.find('input[type="password"]').setValue('secret1')
    const change = wrapper.findAll('button.auth-link').find((b) => b.text().includes('换一个手机号'))
    await change.trigger('click')
    await flushPromises()
    await router.push('/portal/login?view=password&phone=18169909679')
    await flushPromises()
    expect(wrapper.find('input[type="password"]').element.value).toBe('')
  })
})

describe('phone inputs are not autofilled by the browser', () => {
  it.each(['register', 'sms', 'password', 'reset', ''])('view=%s', async (v) => {
    const { wrapper } = await openLogin(`/portal/login${v ? `?view=${v}` : ''}`)
    const phones = wrapper.findAll('input[type="tel"]')
    expect(phones.length).toBeGreaterThan(0)
    for (const p of phones) expect(p.attributes('autocomplete')).toBe('off')
  })
})

describe('SMS code button and unregistered numbers', () => {
  const codeBtn = (w) => w.find('.code-row button')

  it('the countdown belongs to the number it started for', async () => {
    api.sendLoginCode.mockResolvedValue({})
    const { wrapper } = await openLogin('/portal/login?view=sms&phone=18100000001')
    await codeBtn(wrapper).trigger('click')
    await flushPromises()
    expect(codeBtn(wrapper).element.disabled).toBe(true)
    expect(codeBtn(wrapper).text()).toMatch(/^\d+s$/)
    await wrapper.find('#sms-phone').setValue('18100000002')
    expect(codeBtn(wrapper).element.disabled).toBe(false)
    expect(codeBtn(wrapper).text()).toBe('获取验证码')
    await wrapper.find('#sms-phone').setValue('18100000001')
    expect(codeBtn(wrapper).element.disabled).toBe(true)
  })

  it('an empty number is refused before any request', async () => {
    const { wrapper } = await openLogin('/portal/login?view=sms')
    await codeBtn(wrapper).trigger('click')
    await flushPromises()
    expect(api.sendLoginCode).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('请先填写手机号')
  })

  it('an unregistered number sent to sign-up says why', async () => {
    const e = new Error('phone not registered')
    e.code = 'PHONE_UNKNOWN'
    api.sendLoginCode.mockRejectedValue(e)
    const { wrapper, router } = await openLogin('/portal/login?view=sms&phone=18100000003')
    await codeBtn(wrapper).trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.query.view).toBe('register')
    expect(wrapper.find('.auth-note').text()).toContain('还没有注册')
    expect(wrapper.find('#reg-phone').element.value).toBe('18100000003')
  })
})

describe('forgot password (A2)', () => {
  it('the reset view is reachable and rejects mismatched passwords before calling the server', async () => {
    const { wrapper } = await openLogin('/portal/login?view=reset')
    expect(wrapper.find('#reset-phone').exists()).toBe(true)
    await wrapper.find('#reset-phone').setValue('13800000000')
    await wrapper.find('#reset-code').setValue('123456')
    await wrapper.find('#reset-password').setValue('abcdef')
    await wrapper.find('#reset-password-2').setValue('abcdeg')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(api.resetPassword).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('两次输入的密码不一致')
  })

  it('the email tab asks for the reset code', async () => {
    const { wrapper } = await openLogin('/portal/login?view=reset&mode=email')
    expect(wrapper.find('#reset-email').exists()).toBe(true)
    expect(wrapper.find('#reset-token').exists()).toBe(true)
    expect(wrapper.find('#reset-phone').exists()).toBe(false)
  })

  it('a successful reset goes back to the sign-in page', async () => {
    api.resetPassword.mockResolvedValue({ ok: true })
    const { wrapper, router } = await openLogin('/portal/login?view=reset')
    await wrapper.find('#reset-phone').setValue('13800000000')
    await wrapper.find('#reset-code').setValue('123456')
    await wrapper.find('#reset-password').setValue('abcdef')
    await wrapper.find('#reset-password-2').setValue('abcdef')
    await wrapper.find('form').trigger('submit')
    await flushPromises()
    expect(api.resetPassword).toHaveBeenCalledWith({ phone: '13800000000', code: '123456', new_password: 'abcdef' })
    expect(router.currentRoute.value.path).toBe('/portal/login')
    expect(router.currentRoute.value.query.notice).toBe('updated')
  })

  it('the console login does not offer self reset', async () => {
    const { wrapper } = await openLogin('/login')
    expect(wrapper.text()).toContain('忘记密码请联系平台管理员')
  })
})

describe('login log (A3)', () => {
  const rows = [
    { id: 2, created_at: '2026-12-11 10:00:00', entry: 'portal', method: 'sms', result: 'fail', reason: 'CODE_EXPIRED', ip: '10.0.0.8', user_id: 7, login_name: '13800000000' },
    { id: 1, created_at: '2026-12-11 09:00:00', entry: 'console', method: 'password', result: 'ok', ip: '10.0.0.9', user_id: 1, user_name: 'admin' },
  ]

  it('own view uses the self endpoint and hides the filter and account column', async () => {
    api.myLoginLog.mockResolvedValue({ items: rows, total: 2 })
    const w = mount(LoginLogPanel)
    await flushPromises()
    expect(api.myLoginLog).toHaveBeenCalledTimes(1)
    expect(api.listLoginLog).not.toHaveBeenCalled()
    expect(w.find('form.filter-board').exists()).toBe(false)
    expect(w.findAll('tbody tr')).toHaveLength(2)
    expect(w.text()).toContain('短信验证码')
    expect(w.text()).toContain('验证码错误或已过期')
  })

  it('staff view sends the filters to the staff endpoint', async () => {
    api.listLoginLog.mockResolvedValue({ items: rows, total: 2 })
    const w = mount(LoginLogPanel, { props: { staff: true } })
    await flushPromises()
    expect(api.listLoginLog).toHaveBeenCalledTimes(1)
    expect(w.text()).toContain('admin')
    const selects = w.findAll('select')
    await selects[1].setValue('fail')
    await w.find('input[inputmode="numeric"]').setValue('7')
    await w.find('form').trigger('submit')
    await flushPromises()
    const last = api.listLoginLog.mock.calls.at(-1)[0]
    expect(last).toMatchObject({ user_id: '7', result: 'fail', page: 1 })
  })

  it('shows the server error instead of an empty table', async () => {
    api.myLoginLog.mockRejectedValue(new Error('boom'))
    const w = mount(LoginLogPanel)
    await flushPromises()
    expect(w.find('.alert.err').text()).toContain('boom')
  })
})
