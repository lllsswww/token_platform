import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

vi.mock('./api', () => ({
  api: new Proxy({}, { get: () => () => Promise.resolve({}) }),
}))

import App from './App.vue'
import { clearSession } from './auth'

const Page = { template: '<div class="login-page">login</div>' }
let w

afterEach(() => {
  w?.unmount()
  w = null
  clearSession()
})

describe('first paint of a login page', () => {
  it('draws no console shell before the first navigation has settled', async () => {
    let release
    // Opened on /login: installing the router starts the first navigation. The real guard
    // waits for the session probe, so hold it the same way.
    const history = createMemoryHistory()
    history.replace('/login')
    const router = createRouter({
      history,
      routes: [{ path: '/login', component: Page, meta: { public: true, login: 'console' } }],
    })
    router.beforeEach(() => new Promise((resolve) => { release = () => resolve(true) }))
    w = mount(App, { attachTo: document.body, global: { plugins: [router] } })
    await flushPromises()
    expect(w.find('.sidebar').exists()).toBe(false)
    expect(w.find('.userchip').exists()).toBe(false)
    expect(w.find('.auth-shell').exists()).toBe(true)
    expect(w.find('.login-page').exists()).toBe(false)

    release()
    await router.isReady()
    await flushPromises()
    expect(w.find('.login-page').exists()).toBe(true)
    expect(w.find('.sidebar').exists()).toBe(false)
  })
})

