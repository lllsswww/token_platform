import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter, START_LOCATION } from 'vue-router'

vi.mock('./api', () => ({
  api: { logout: vi.fn(), me: vi.fn() },
}))

import { api } from './api'
import { applyIdentity, session, setLoginSurface } from './auth'
import { bootSession, resetBootForTests } from './boot'
import { dropPhoneOnLoad, expireIdleSession, guardLoginRedirect, installSessionFlow } from './session-flow'
import { currentTabId, listenLogout, resetChannelForTests } from './session-channel'
import { LOGOUT_REASONS, reasonText } from './session-reason'

// A BroadcastChannel that behaves like the browser's: a message reaches every
// OTHER channel object with the same name, not the one that sent it.
class FakeChannel {
  static all = new Set()
  constructor(name) {
    this.name = name
    this.listeners = new Set()
    FakeChannel.all.add(this)
  }
  postMessage(data) {
    for (const other of FakeChannel.all) {
      if (other === this || other.name !== this.name) continue
      for (const fn of other.listeners) fn({ data })
    }
  }
  addEventListener(_type, fn) { this.listeners.add(fn) }
  removeEventListener(_type, fn) { this.listeners.delete(fn) }
  close() { FakeChannel.all.delete(this) }
}

const identity = {
  user: { id: 7, name: 'ops' },
  roles: ['platform_admin'],
  capabilities: ['sku.read'],
  data_scope: { type: 'platform' },
}

const Blank = { template: '<div />' }

function makeRouter() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/login', component: Blank, meta: { public: true } },
      { path: '/portal/login', component: Blank, meta: { public: true } },
      { path: '/home', component: Blank },
      { path: '/tenants', component: Blank },
    ],
  })
  return router
}

function setLandCookie(on) {
  document.cookie = on ? 'cp_land=1; path=/' : 'cp_land=; Max-Age=0; path=/'
}

let dispose = null

beforeEach(() => {
  vi.clearAllMocks()
  resetChannelForTests()
  FakeChannel.all.clear()
  vi.stubGlobal('BroadcastChannel', FakeChannel)
  setLandCookie(false)
  resetBootForTests()
  session.loaded = false
  applyIdentity(null)
  setLoginSurface('console')
  api.logout.mockResolvedValue({})
})

afterEach(() => {
  dispose?.()
  dispose = null
  resetChannelForTests()
  vi.unstubAllGlobals()
})

describe('reasonText', () => {
  it('has text for the four reasons and nothing for anything else', () => {
    for (const key of ['refresh', 'expired', 'idle', 'other_tab']) expect(reasonText(key)).toBe(LOGOUT_REASONS[key])
    expect(reasonText('other_tab')).toContain('其他窗口')
    expect(reasonText('')).toBe('')
    expect(reasonText('toString')).toBe('')
    expect(reasonText('__proto__')).toBe('')
    expect(reasonText(undefined)).toBe('')
    expect(reasonText(['idle'])).toBe('')
  })
})

describe('guardLoginRedirect', () => {
  it('keeps the whole path with its query string, and marks the first navigation as a refresh', () => {
    const to = { fullPath: '/tenants?q=a&page=2#x' }
    expect(guardLoginRedirect(to, START_LOCATION)).toEqual({
      path: '/login',
      query: { redirect: '/tenants?q=a&page=2#x', reason: 'refresh' },
    })
  })

  it('later navigations carry no reason', () => {
    const q = guardLoginRedirect({ fullPath: '/tenants?q=a' }, { path: '/home' })
    expect(q.query).toEqual({ redirect: '/tenants?q=a' })
  })

  it('goes to the portal login when that is the entrance in use', () => {
    setLoginSurface('portal')
    expect(guardLoginRedirect({ fullPath: '/home' }, { path: '/x' }).path).toBe('/portal/login')
  })
})

describe('dropPhoneOnLoad: a refresh does not bring the phone number back', () => {
  const login = (query) => ({ path: '/portal/login', query, hash: '', meta: { login: 'portal', public: true } })

  it('the first navigation of a page load loses ?phone and keeps the rest', () => {
    const r = dropPhoneOnLoad(login({ view: 'password', phone: '18169909679', redirect: '/home' }), START_LOCATION)
    expect(r).toEqual({ path: '/portal/login', query: { view: 'password', redirect: '/home' }, hash: '', replace: true })
  })

  it('moving between views inside the page keeps it', () => {
    expect(dropPhoneOnLoad(login({ view: 'password', phone: '18169909679' }), { path: '/portal/login' })).toBeNull()
  })

  it('nothing to do without a phone, or on a page that is not a login page', () => {
    expect(dropPhoneOnLoad(login({ view: 'sms' }), START_LOCATION)).toBeNull()
    expect(dropPhoneOnLoad({ path: '/tenants', query: { phone: '1' }, meta: {} }, START_LOCATION)).toBeNull()
  })

  it('the router ends on the login URL without the phone (the redirect is not repeated)', async () => {
    const Blank = { template: '<div />' }
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/portal/login', component: Blank, meta: { public: true, login: 'portal' } }],
    })
    router.beforeEach((to, from) => dropPhoneOnLoad(to, from) || true)
    await router.push('/portal/login?view=password&phone=18169909679')
    expect(router.currentRoute.value.fullPath).toBe('/portal/login?view=password')
  })
})

describe('401 from the server', () => {
  it('goes to the login page with redirect = the page the user was on, and reason=expired', async () => {
    const router = makeRouter()
    await router.push('/tenants?q=acme')
    applyIdentity(identity)
    dispose = installSessionFlow(router)

    window.dispatchEvent(new CustomEvent('cp:unauthorized', { detail: '' }))
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/login'))

    expect(router.currentRoute.value.query).toEqual({ redirect: '/tenants?q=acme', reason: 'expired' })
    expect(session.user).toBeNull()
    expect(session.loaded).toBe(true)
  })

  it('a disabled account keeps the old error query and has no reason or redirect', async () => {
    const router = makeRouter()
    await router.push('/tenants')
    applyIdentity(identity)
    dispose = installSessionFlow(router)

    window.dispatchEvent(new CustomEvent('cp:unauthorized', { detail: 'ACCOUNT_DISABLED' }))
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/login'))

    expect(router.currentRoute.value.query).toEqual({ error: 'account_disabled' })
  })

  it('already on the login page: nothing to do, the query is left alone', async () => {
    const router = makeRouter()
    await router.push('/login?reason=idle')
    dispose = installSessionFlow(router)

    window.dispatchEvent(new CustomEvent('cp:unauthorized', { detail: '' }))
    await Promise.resolve()

    expect(router.currentRoute.value.fullPath).toBe('/login?reason=idle')
  })

  it('a late 401 after the session was already ended does not overwrite the reason', async () => {
    const router = makeRouter()
    await router.push('/login?reason=other_tab')
    applyIdentity(null)
    dispose = installSessionFlow(router)
    window.dispatchEvent(new CustomEvent('cp:unauthorized', { detail: '' }))
    await Promise.resolve()
    expect(router.currentRoute.value.query.reason).toBe('other_tab')
  })
})

describe('other tabs (BroadcastChannel cp-session)', () => {
  it('a tab that starts without cp_land announces BEFORE it calls api.logout', async () => {
    const order = []
    const other = new FakeChannel('cp-session')
    other.addEventListener('message', () => order.push('announced'))
    api.logout.mockImplementation(async () => {
      order.push('logout')
      return {}
    })

    await bootSession()

    expect(order).toEqual(['announced', 'logout'])
  })

  it('the announcement still goes out when api.logout fails', async () => {
    const seen = vi.fn()
    new FakeChannel('cp-session').addEventListener('message', seen)
    api.logout.mockRejectedValue(new Error('down'))
    await bootSession()
    expect(seen).toHaveBeenCalledTimes(1)
  })

  it('cp_land (SSO landing) does not announce and does not log out', async () => {
    const seen = vi.fn()
    new FakeChannel('cp-session').addEventListener('message', seen)
    setLandCookie(true)
    api.me.mockResolvedValue(identity)

    await bootSession()

    expect(seen).not.toHaveBeenCalled()
    expect(api.logout).not.toHaveBeenCalled()
    expect(session.user?.name).toBe('ops')
  })

  it('the signed-in tab goes to the login page at once, with reason=other_tab and its own path', async () => {
    const tabA = makeRouter()
    await tabA.push('/tenants?q=acme')
    applyIdentity(identity)
    dispose = installSessionFlow(tabA)

    // tab B (another page load) starts: its boot announces and logs out
    new FakeChannel('cp-session').postMessage({ type: 'logout', reason: 'other_tab', from: 'tab-b' })
    await vi.waitFor(() => expect(tabA.currentRoute.value.path).toBe('/login'))

    expect(tabA.currentRoute.value.query).toEqual({ redirect: '/tenants?q=acme', reason: 'other_tab' })
    expect(session.user).toBeNull()
    expect(api.logout).not.toHaveBeenCalled() // the server session is already gone
  })

  it('a tab that is not signed in ignores the message', async () => {
    const router = makeRouter()
    await router.push('/login')
    dispose = installSessionFlow(router)

    new FakeChannel('cp-session').postMessage({ type: 'logout', reason: 'other_tab', from: 'tab-b' })
    await Promise.resolve()

    expect(router.currentRoute.value.fullPath).toBe('/login')
  })

  it('a tab never reacts to its own announcement', () => {
    const handler = vi.fn()
    const stop = listenLogout(handler)
    new FakeChannel('cp-session').postMessage({ type: 'logout', reason: 'other_tab', from: currentTabId })
    expect(handler).not.toHaveBeenCalled()
    new FakeChannel('cp-session').postMessage({ type: 'something-else', from: 'x' })
    expect(handler).not.toHaveBeenCalled()
    stop()
  })

  it('without BroadcastChannel nothing breaks', async () => {
    vi.unstubAllGlobals()
    vi.stubGlobal('BroadcastChannel', undefined)
    resetChannelForTests()
    await expect(bootSession()).resolves.toBeUndefined()
    expect(api.logout).toHaveBeenCalledTimes(1)
    expect(listenLogout(() => {})).toBeTypeOf('function')
  })
})

describe('expireIdleSession', () => {
  it('logs out on the server, clears the session, and shows the login page with reason=idle and the path', async () => {
    const router = makeRouter()
    await router.push('/tenants?q=acme')
    applyIdentity(identity)

    await expireIdleSession(router)

    expect(api.logout).toHaveBeenCalledTimes(1)
    expect(session.user).toBeNull()
    expect(router.currentRoute.value.path).toBe('/login')
    expect(router.currentRoute.value.query).toEqual({ reason: 'idle', redirect: '/tenants?q=acme' })
  })

  it('still ends locally when the server call fails', async () => {
    const router = makeRouter()
    await router.push('/home')
    applyIdentity(identity)
    api.logout.mockRejectedValue(new Error('down'))

    await expireIdleSession(router)

    expect(session.user).toBeNull()
    expect(router.currentRoute.value.query.reason).toBe('idle')
  })

  it('does nothing when nobody is signed in', async () => {
    const router = makeRouter()
    await router.push('/login')
    await expireIdleSession(router)
    expect(api.logout).not.toHaveBeenCalled()
  })
})
