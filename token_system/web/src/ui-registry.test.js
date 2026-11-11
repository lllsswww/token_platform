import { describe, expect, it } from 'vitest'
import { menuVisible, pageByPath, registry } from './ui-registry'

describe('menuVisible', () => {
  it('hides console-only pages from tenants and portal-only pages from the platform', () => {
    const consoleOnly = { surface: 'console' }
    const portalOnly = { surface: 'portal' }
    expect(menuVisible(consoleOnly, 'platform')).toBe(true)
    expect(menuVisible(consoleOnly, 'tenant')).toBe(false)
    expect(menuVisible(portalOnly, 'tenant')).toBe(true)
    expect(menuVisible(portalOnly, 'platform')).toBe(false)
  })

  it('treats a missing surface as shared', () => {
    expect(menuVisible({}, 'tenant')).toBe(true)
    expect(menuVisible({}, 'platform')).toBe(true)
    expect(menuVisible(undefined, 'platform')).toBe(true)
  })

  it('hides platform-scoped pages from tenants even on shared surfaces', () => {
    expect(menuVisible({ surface: 'both', scope: 'platform' }, 'tenant')).toBe(false)
    expect(menuVisible({ surface: 'both', scope: 'platform' }, 'platform')).toBe(true)
  })

  it('filters the real registry per scope without dropping everything', () => {
    const platform = registry.filter((p) => p.menu && menuVisible(p, 'platform'))
    const tenant = registry.filter((p) => p.menu && menuVisible(p, 'tenant'))
    expect(platform.length).toBeGreaterThan(0)
    expect(tenant.length).toBeGreaterThan(0)
    expect(tenant.length).not.toBe(platform.length)
  })
})

describe('pageByPath', () => {
  it('finds a registered page and returns null for others', () => {
    expect(pageByPath(registry[0].path)).toBe(registry[0])
    expect(pageByPath('/no/such/page')).toBeNull()
  })
})
