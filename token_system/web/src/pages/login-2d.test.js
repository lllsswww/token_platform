import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

vi.mock('../api', () => ({
  api: {
    authMethods: vi.fn(),
    login: vi.fn(),
    getKYC: vi.fn(),
  },
}))

import { api } from '../api'
import { applyIdentity, session } from '../auth'
import { LOGOUT_REASONS } from '../session-reason'
import Login from './Login.vue'

const Blank = { template: '<div />' }

const platformIdentity = {
  user: { id: 1, name: 'admin' },
  roles: ['platform_admin'],
  capabilities: ['tenant.read'],
  data_scope: { type: 'platform' },
}

async function open(fullPath) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/login', component: Login, meta: { public: true, login: 'console' } },
      { path: '/portal/login', component: Login, meta: { public: true, login: 'portal' } },
      { path: '/home', component: Blank },
      { path: '/tenants', component: Blank },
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

describe('login page: why the session ended (batch 2D)', () => {
  it.each(['refresh', 'expired', 'idle', 'other_tab'])('reason=%s shows its text', async (reason) => {
    const { wrapper } = await open(`/login?reason=${reason}`)
    expect(wrapper.find('.auth-note').text()).toBe(LOGOUT_REASONS[reason])
  })

  it('the other-window reason says so', async () => {
    const { wrapper } = await open('/login?reason=other_tab')
    expect(wrapper.find('.auth-note').text()).toContain('在其他窗口登录或刷新')
  })

  it('no reason, no note; an unknown reason is ignored', async () => {
    expect((await open('/login')).wrapper.find('.auth-note').exists()).toBe(false)
    expect((await open('/login?reason=bogus')).wrapper.find('.auth-note').exists()).toBe(false)
  })

  it('also shows on the portal login', async () => {
    const { wrapper } = await open('/portal/login?reason=idle')
    expect(wrapper.text()).toContain(LOGOUT_REASONS.idle)
  })

  it('an error from the URL wins over the reason text', async () => {
    const { wrapper } = await open('/login?reason=expired&error=account_disabled')
    expect(wrapper.find('.alert.err').text()).toContain('账号已停用')
    expect(wrapper.find('.auth-note').exists()).toBe(false)
  })
})

describe('login page: back to where the user was', () => {
  it('after a refresh and a new login the user lands on the page they were on, query string included', async () => {
    api.login.mockResolvedValue(platformIdentity)
    const { router, wrapper } = await open(`/login?reason=refresh&redirect=${encodeURIComponent('/tenants?q=acme&page=2')}`)

    await wrapper.find('#login-name').setValue('admin')
    await wrapper.find('#login-password').setValue('secret')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(router.currentRoute.value.fullPath).toBe('/tenants?q=acme&page=2')
  })

  it('without a redirect it goes home', async () => {
    api.login.mockResolvedValue(platformIdentity)
    const { router, wrapper } = await open('/login?reason=idle')

    await wrapper.find('#login-name').setValue('admin')
    await wrapper.find('#login-password').setValue('secret')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(router.currentRoute.value.fullPath).toBe('/home')
  })

  it('a redirect to somewhere else is not followed', async () => {
    api.login.mockResolvedValue(platformIdentity)
    const { router, wrapper } = await open(`/login?redirect=${encodeURIComponent('//evil.example/x')}`)

    await wrapper.find('#login-name').setValue('admin')
    await wrapper.find('#login-password').setValue('secret')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(router.currentRoute.value.fullPath).toBe('/home')
  })
})
