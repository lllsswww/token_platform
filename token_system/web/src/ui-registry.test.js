import { describe, expect, it } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import { menuVisible, pageByPath, registry } from './ui-registry'
import { routes } from './routes'
import { CONSOLE_GROUPS, PORTAL_GROUPS, buildGroups } from './nav-groups'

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

  it('keeps the folded console pages out of the menu and leaves the identity source', () => {
    const consoleMenu = registry.filter((p) => p.menu && menuVisible(p, 'platform')).map((p) => p.path)
    for (const path of ['/models', '/prices', '/counters', '/routing', '/metering', '/holds', '/capabilities', '/compute/inventory', '/resource-overview']) {
      expect(consoleMenu, path).not.toContain(path)
    }
    expect(menuVisible(pageByPath('/models'), 'tenant')).toBe(true)
    expect(menuVisible(pageByPath('/prices'), 'platform')).toBe(false)
    expect(menuVisible(pageByPath('/counters'), 'tenant')).toBe(false)
    expect(consoleMenu).toContain('/idps')
    expect(consoleMenu).toContain('/channels')
    expect(consoleMenu).toContain('/pipeline')
  })

  it('keeps recharge on the portal and out of the console menu', () => {
    const page = pageByPath('/recharges')
    expect(menuVisible(page, 'platform')).toBe(false)
    expect(menuVisible(page, 'tenant')).toBe(true)
    const consoleMenu = registry.filter((p) => p.menu && menuVisible(p, 'platform')).map((p) => p.path)
    expect(consoleMenu).not.toContain('/recharges')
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

// Batch 4C regrouped the console menu. Paths did not change; this keeps it so:
// every page in the registry, and every path an old link or bookmark may carry,
// still resolves to a page.
describe('every path stays reachable', () => {
  const router = createRouter({ history: createMemoryHistory(), routes })

  // Follow redirects the way the router does, until a page (or nothing) is left.
  function landing(path, depth = 0) {
    const resolved = router.resolve(path)
    const record = resolved.matched[resolved.matched.length - 1]
    if (!record) return null
    if (record.redirect === undefined) return resolved
    if (depth > 4) return null
    const target = typeof record.redirect === 'function' ? record.redirect(resolved) : record.redirect
    const next = typeof target === 'string' ? target : router.resolve(target).fullPath
    return landing(next, depth + 1)
  }

  it('resolves every registry path', () => {
    const lost = registry.map((p) => p.path).filter((path) => !landing(path))
    expect(lost).toEqual([])
  })

  // The paths that existed before the regrouping and the ones that are only
  // redirects (/orders, /bills, /usage ...). None of them may be dropped.
  const OLD_PATHS = [
    '/home', '/channels', '/routes', '/routing', '/tenants', '/tokens', '/token-blacklist', '/models',
    '/billing-details', '/playground', '/api-guide', '/usage', '/metering', '/pipeline', '/ledger', '/holds',
    '/recharges', '/orders', '/bills', '/invoices', '/recon-tickets', '/billing-guide', '/catalog', '/bundles',
    '/provisioning', '/resources', '/prices', '/health', '/traces', '/alerts', '/audit', '/inbox',
    '/notify-subscriptions', '/notify-deliveries', '/compute/pools', '/compute/inventory', '/compute/instances',
    '/knowledge-bases', '/tools', '/agents', '/rate-limits', '/account-center', '/quotas', '/budgets', '/members',
    '/validate', '/safety', '/counters', '/users', '/idps', '/roles', '/capabilities', '/kyc', '/kyc-review',
    '/accounts', '/credits', '/payments', '/cashier/order/O1', '/cashier/P1',
  ]

  it.each(OLD_PATHS)('%s still lands on a page', (path) => {
    const page = landing(path)
    expect(page).not.toBeNull()
    expect(page.matched.length).toBeGreaterThan(0)
  })

  it('keeps the query string of the redirects that carry one', () => {
    expect(landing('/bundles?x=1').fullPath).toContain('view=bundle')
    expect(landing('/usage?member=7').fullPath).toContain('section=usage')
    expect(landing('/orders?q=O1').fullPath).toContain('section=orders')
  })
})

describe('menu groups', () => {
  const everything = registry.filter((p) => p.menu)

  it('every console page sits in a known group', () => {
    const unknown = registry
      .filter((p) => p.menu && menuVisible(p, 'platform') && !CONSOLE_GROUPS.includes(p.group))
      .map((p) => `${p.path} -> ${p.group}`)
    expect(unknown).toEqual([])
  })

  it('no console group is a folder around a single page', () => {
    const groups = buildGroups(everything.filter((p) => menuVisible(p, 'platform')))
    expect(groups.map((g) => g.name)).toEqual(CONSOLE_GROUPS.filter((n) => groups.some((g) => g.name === n)))
    for (const g of groups) expect(g.items.length, g.name).toBeGreaterThanOrEqual(2)
  })

  it('every console group is used (no dead names in the order list)', () => {
    const used = new Set(everything.filter((p) => menuVisible(p, 'platform')).map((p) => p.group))
    for (const name of CONSOLE_GROUPS) expect(used.has(name), name).toBe(true)
  })

  it('product management is one entry for the operator and the shop for the customer', () => {
    const page = pageByPath('/catalog')
    expect(page.name).toBe('商品管理')
    expect(page.portalName).toBe('商品广场')
    expect(page.group).toBe('资源与库存')
  })

  it('the customer portal keeps its own seven groups', () => {
    const groups = buildGroups(everything.filter((p) => menuVisible(p, 'tenant')), { portal: true, strict: true })
    expect(groups.length).toBeGreaterThan(0)
    for (const g of groups) expect(PORTAL_GROUPS).toContain(g.name)
  })

  it('pages that are not in the menu still carry a group, for the breadcrumb', () => {
    const hidden = registry.filter((p) => !p.menu && menuVisible(p, 'platform') && p.path !== '/home' && p.path !== '/forbidden')
    const without = hidden.filter((p) => !CONSOLE_GROUPS.includes(p.group)).map((p) => p.path)
    expect(without).toEqual([])
  })
})
