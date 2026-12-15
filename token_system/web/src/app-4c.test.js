import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'

const mocks = {}
vi.mock('./api', () => ({
  api: new Proxy({}, { get: (_t, name) => (...a) => (mocks[name] ? mocks[name](...a) : Promise.resolve({})) }),
}))

import App from './App.vue'
import { applyIdentity, clearSession } from './auth'
import { closeSearch, searchState } from './composables/useGlobalSearch'
import { reloadMotionPref } from './composables/useMotion'
import { MOTION_KEY } from './motion-pref'
import { CONSOLE_GROUPS } from './nav-groups'
import { registry } from './ui-registry'

const Blank = { template: '<div />' }
let router
let w
let rafCalls

const ALL_CAPS = [...new Set(registry.flatMap((p) => p.caps))]

function platform(name = 'ops') {
  applyIdentity({ user: { id: 1, name }, capabilities: ALL_CAPS, data_scope: { type: 'platform' } })
}
function customer() {
  applyIdentity({ user: { id: 2, name: 'cust' }, capabilities: ['sku.read', 'token.read', 'billing.read'], data_scope: { type: 'tenant', tenant_id: 7 } })
}

async function boot(path, setup = () => {}) {
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/login', component: Blank, meta: { public: true, login: 'console' } },
      ...registry.map((p) => ({ path: p.path, component: Blank })),
    ],
  })
  setup()
  await router.push(path)
  await router.isReady()
  w = mount(App, { attachTo: document.body, global: { plugins: [router] } })
  await flushPromises()
}
const group = (name) => w.find(`[data-nav-group="${name}"]`)
const openGroups = () => w.findAll('.nav-group.open').map((g) => g.attributes('data-nav-group'))
const move = (x = 400, y = 300) => {
  const ev = new Event('pointermove')
  ev.clientX = x
  ev.clientY = y
  ev.pointerType = 'mouse'
  window.dispatchEvent(ev)
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  reloadMotionPref()
  rafCalls = 0
  window.requestAnimationFrame = vi.fn(() => { rafCalls += 1; return rafCalls })
  window.cancelAnimationFrame = vi.fn()
  closeSearch()
})
afterEach(() => {
  w?.unmount()
  w = null
  clearSession()
  closeSearch()
})

describe('console sidebar groups', () => {
  it('shows every console group, none of them a folder around one page', async () => {
    await boot('/home', platform)
    const names = w.findAll('.nav-group').map((g) => g.attributes('data-nav-group'))
    expect(names).toEqual(CONSOLE_GROUPS)
    for (const g of w.findAll('.nav-group')) {
      expect(g.findAll('.nav-group-items a').length, g.attributes('data-nav-group')).toBeGreaterThanOrEqual(2)
    }
  })

  it('opens the group of the page you land on, and only that one (what a refresh and re-login does)', async () => {
    await boot('/compute/pools', platform)
    expect(openGroups()).toEqual(['资源与库存'])
    expect(group('资源与库存').find('.nav-group-toggle').attributes('aria-expanded')).toBe('true')
    expect(group('权限').find('.nav-group-toggle').attributes('aria-expanded')).toBe('false')
  })

  it('opens it on the first page after signing in, coming from the login page', async () => {
    await boot('/login')
    expect(w.findAll('.nav-group')).toHaveLength(0)
    platform()
    await router.push('/audit')
    await flushPromises()
    expect(openGroups()).toEqual(['观测与审计'])
  })

  it('keeps earlier groups open while you move on, and opens the new one', async () => {
    await boot('/tenants', platform)
    expect(openGroups()).toEqual(['租户与账户'])
    await router.push('/catalog')
    await flushPromises()
    expect(openGroups().sort()).toEqual(['资源与库存', '租户与账户'].sort())
  })

  it('a group the user closed by hand stays closed until a page of it is opened again', async () => {
    await boot('/tenants', platform)
    await group('租户与账户').find('.nav-group-toggle').trigger('click')
    expect(openGroups()).toEqual([])
    await router.push('/tenants?x=1') // same page: nothing reopens it
    await flushPromises()
    expect(openGroups()).toEqual([])
    await router.push('/tokens') // another page of the same group
    await flushPromises()
    expect(openGroups()).toEqual(['租户与账户'])
  })

  it('marks the group of the current page even while it is collapsed', async () => {
    await boot('/tenants', platform)
    await group('租户与账户').find('.nav-group-toggle').trigger('click')
    expect(group('租户与账户').classes()).toContain('has-current')
    expect(group('权限').classes()).not.toContain('has-current')
  })

  it('remembers a manual choice for this account in this tab, and does not give it to another account', async () => {
    await boot('/home', platform)
    await group('权限').find('.nav-group-toggle').trigger('click')
    expect(openGroups()).toEqual(['权限'])
    w.unmount()
    clearSession()

    await boot('/home', () => platform())
    expect(openGroups()).toEqual(['权限'])
    w.unmount()
    clearSession()

    await boot('/home', () => platform('someone-else'))
    expect(openGroups()).toEqual([])
  })

  it('signing out forgets the choices', async () => {
    mocks.logout = vi.fn(async () => ({}))
    await boot('/home', platform)
    await group('权限').find('.nav-group-toggle').trigger('click')
    expect(sessionStorage.getItem('nav-open-groups:ops')).not.toBeNull()
    await w.find('.userchip .btn').trigger('click')
    await flushPromises()
    expect(sessionStorage.getItem('nav-open-groups:ops')).toBeNull()
  })

  it('the breadcrumb names the group between the dashboard and the page', async () => {
    await boot('/compute/pools', platform)
    const crumb = w.find('.crumb')
    expect(crumb.text().replace(/\s+/g, '')).toBe('仪表盘/资源与库存/计算池')
    expect(crumb.find('[data-crumb-group]').text()).toBe('资源与库存')
    expect(crumb.find('[aria-current="page"]').text()).toBe('计算池')
  })

  it('product management sits with resources, and the price overview is not a menu entry', async () => {
    await boot('/catalog', platform)
    const links = group('资源与库存').findAll('.nav-group-items a').map((a) => a.text())
    expect(links).toContain('商品管理')
    expect(links).not.toContain('价格总览')
    expect(links).not.toContain('资源库存')
    expect(links).not.toContain('资源总览')
    expect(w.find('.crumb').text()).toContain('商品管理')
  })
})

describe('ambient background', () => {
  it('is not drawn in the console, and no animation frame is ever requested', async () => {
    await boot('/home', platform)
    expect(w.find('[data-ambient]').exists()).toBe(false)
    move()
    move(500, 200)
    await flushPromises()
    expect(rafCalls).toBe(0)
  })

  it('is drawn on the login page, and runs frames only while the pointer moves', async () => {
    await boot('/login')
    expect(w.find('[data-ambient]').exists()).toBe(true)
    expect(rafCalls).toBe(0) // idle: no loop
    move()
    expect(rafCalls).toBe(1)
  })

  it('goes away when the user signs in (the console is quiet) and stops listening', async () => {
    await boot('/login')
    expect(w.find('[data-ambient]').exists()).toBe(true)
    platform()
    await router.push('/home')
    await flushPromises()
    expect(w.find('[data-ambient]').exists()).toBe(false)
    move()
    expect(rafCalls).toBe(0)
  })

  it('the setting "始终开启" brings it to the console, and "关闭" removes it from the login page', async () => {
    await boot('/home', platform)
    const select = w.find('[data-motion-select]')
    expect(select.element.value).toBe('auto')
    await select.setValue('on')
    await flushPromises()
    expect(localStorage.getItem(MOTION_KEY)).toBe('on')
    expect(w.find('[data-ambient]').exists()).toBe(true)
    move()
    expect(rafCalls).toBe(1)

    await select.setValue('off')
    await flushPromises()
    expect(localStorage.getItem(MOTION_KEY)).toBe('off')
    expect(w.find('[data-ambient]').exists()).toBe(false)
    const before = rafCalls
    move(10, 10)
    expect(rafCalls).toBe(before)

    await select.setValue('auto')
    expect(localStorage.getItem(MOTION_KEY)).toBeNull()
  })

  it('"关闭" also applies to the login page', async () => {
    localStorage.setItem(MOTION_KEY, 'off')
    reloadMotionPref()
    await boot('/login')
    expect(w.find('[data-ambient]').exists()).toBe(false)
  })

  it('the customer portal has it on the home page only', async () => {
    await boot('/home', customer)
    expect(w.find('[data-ambient]').exists()).toBe(true)
    await router.push('/tokens')
    await flushPromises()
    expect(w.find('[data-ambient]').exists()).toBe(false)
    await router.push('/home')
    await flushPromises()
    expect(w.find('[data-ambient]').exists()).toBe(true)
  })

  it('a hidden tab stops the frames and pauses the CSS animation', async () => {
    await boot('/login')
    move()
    expect(rafCalls).toBe(1)
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => true })
    document.dispatchEvent(new Event('visibilitychange'))
    expect(window.cancelAnimationFrame).toHaveBeenCalled()
    expect(w.find('[data-ambient]').classes()).toContain('is-paused')
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => false })
    document.dispatchEvent(new Event('visibilitychange'))
  })

  it('the OS "reduce motion" setting beats "始终开启"', async () => {
    const listeners = []
    window.matchMedia = vi.fn(() => ({ matches: true, addEventListener: (_t, fn) => listeners.push(fn), removeEventListener: vi.fn() }))
    localStorage.setItem(MOTION_KEY, 'on')
    reloadMotionPref()
    try {
      await boot('/login')
      expect(w.find('[data-ambient]').exists()).toBe(false)
      // the user turns reduced motion off in the OS while the page is open
      listeners.forEach((fn) => fn({ matches: false }))
      await flushPromises()
      expect(w.find('[data-ambient]').exists()).toBe(true)
    } finally {
      delete window.matchMedia
    }
  })
})

describe('Ctrl+K', () => {
  it('opens the quick search for a signed-in account and finds pages', async () => {
    await boot('/home', platform)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, bubbles: true, cancelable: true }))
    await flushPromises()
    expect(searchState.open).toBe(true)
    expect(w.find('[data-gs]').exists()).toBe(true)
    await w.find('[data-gs-input]').setValue('计算池')
    expect(w.find('[data-gs-result] .gs-title').text()).toBe('计算池')
    await w.find('[data-gs]').trigger('keydown', { key: 'Enter' })
    await flushPromises()
    expect(router.currentRoute.value.path).toBe('/compute/pools')
    expect(openGroups()).toContain('资源与库存')
  })

  it('the sidebar button opens it too', async () => {
    await boot('/home', platform)
    await w.find('[data-nav-search]').trigger('click')
    expect(searchState.open).toBe(true)
  })

  it('does nothing on the login page', async () => {
    await boot('/login')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, bubbles: true, cancelable: true }))
    await flushPromises()
    expect(searchState.open).toBe(false)
    expect(w.find('[data-gs]').exists()).toBe(false)
  })

  it('the customer portal has the search too (pages only)', async () => {
    await boot('/home', customer)
    await w.find('[data-nav-search]').trigger('click')
    await flushPromises()
    expect(w.find('[data-gs-input]').attributes('placeholder')).toBe('搜索页面')
  })
})
