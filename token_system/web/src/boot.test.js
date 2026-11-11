import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('./api', () => ({
  api: { logout: vi.fn(), me: vi.fn() },
}))

import { api } from './api'
import { session, applyIdentity } from './auth'
import { bootSession, ensureSession, resetBootForTests } from './boot'

function setLandCookie(on) {
  document.cookie = on ? 'cp_land=1; path=/' : 'cp_land=; Max-Age=0; path=/'
}

const identity = {
  user: { id: 7, name: 'ops' },
  roles: ['platform_admin'],
  capabilities: ['sku.read'],
  data_scope: { type: 'platform' },
}

beforeEach(() => {
  vi.clearAllMocks()
  setLandCookie(false)
  resetBootForTests()
  session.loaded = false
  applyIdentity(null)
})

// D1: refresh = logout is a compliance requirement. These two tests are the
// guard rail; if bootSession starts restoring sessions by default they fail.
describe('bootSession (D1: refresh logs out)', () => {
  it('without cp_land: logs out on the server and clears the local session', async () => {
    applyIdentity(identity) // as if the tab still held a session in memory
    api.logout.mockResolvedValue({})

    await bootSession()

    expect(api.logout).toHaveBeenCalledTimes(1)
    expect(api.me).not.toHaveBeenCalled()
    expect(session.user).toBeNull()
    expect(session.capabilities).toEqual([])
    expect(session.loaded).toBe(true)
  })

  it('without cp_land: still clears the session when the logout call fails', async () => {
    applyIdentity(identity)
    api.logout.mockRejectedValue(new Error('network down'))

    await bootSession()

    expect(session.user).toBeNull()
    expect(session.loaded).toBe(true)
  })

  it('with cp_land: restores the session from /auth/me and does not log out', async () => {
    setLandCookie(true)
    api.me.mockResolvedValue(identity)

    await bootSession()

    expect(api.me).toHaveBeenCalledTimes(1)
    expect(api.logout).not.toHaveBeenCalled()
    expect(session.user?.name).toBe('ops')
    expect(session.capabilities).toEqual(['sku.read'])
    expect(session.loaded).toBe(true)
  })

  it('with cp_land: the cookie is single-use', async () => {
    setLandCookie(true)
    api.me.mockResolvedValue(identity)
    await bootSession()
    expect(document.cookie).not.toContain('cp_land')
  })

  it('with cp_land but /auth/me failing: ends up logged out', async () => {
    setLandCookie(true)
    api.me.mockRejectedValue(new Error('401'))

    await bootSession()

    expect(session.user).toBeNull()
    expect(session.loaded).toBe(true)
  })
})

describe('ensureSession', () => {
  it('boots once however many navigations ask', async () => {
    api.logout.mockResolvedValue({})
    await Promise.all([ensureSession(), ensureSession(), ensureSession()])
    await ensureSession()
    expect(api.logout).toHaveBeenCalledTimes(1)
  })
})
