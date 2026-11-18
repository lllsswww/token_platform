import { describe, expect, it } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import {
  alertSources, capacityTone, countBySeverity, episodeCount, filterAlerts, formatSince, linkAllowed,
  severityLabel, severityTone, silenceActive, sourceLabel, todoRows,
} from './alert-view'

const Blank = { render: () => null }

// the routes the backend links point at, with the capabilities main.js gives them
function testRouter() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/provisioning', component: Blank, meta: { caps: ['provisioning.read'] } },
      { path: '/compute/pools', component: Blank, meta: { caps: ['compute.pool.read'] } },
      { path: '/compute/inventory', component: Blank, meta: { caps: ['compute.pool.read'] } },
      { path: '/catalog', component: Blank, meta: { caps: ['sku.read'] } },
      { path: '/kyc-review', component: Blank, meta: { caps: ['kyc.read'] } },
      { path: '/health', component: Blank, meta: { caps: ['health.read'] } },
      { path: '/open', component: Blank },
    ],
  })
}
const capsOf = (...caps) => (c) => caps.includes(c)

describe('severity and source labels', () => {
  it('labels known values and passes unknown ones through', () => {
    expect(severityLabel('red')).toBe('红')
    expect(severityLabel('yellow')).toBe('黄')
    expect(severityLabel('purple')).toBe('purple')
    expect(severityLabel(undefined)).toBe('')
    expect(sourceLabel('resource')).toBe('资源')
    expect(sourceLabel('controlplane')).toBe('平台依赖')
    expect(sourceLabel('')).toBe('平台依赖') // an alert without a source is the platform's own
    expect(sourceLabel('somewhere')).toBe('somewhere')
  })

  it('never resolves inherited object keys as labels', () => {
    expect(sourceLabel('constructor')).toBe('constructor')
    expect(sourceLabel('toString')).toBe('toString')
  })

  it('maps severity to the tone classes of the dashboard', () => {
    expect(severityTone('red')).toBe('tone-danger')
    expect(severityTone('yellow')).toBe('tone-warn')
    expect(severityTone('info')).toBe('')
  })
})

describe('filtering', () => {
  const items = [
    { id: 'a', severity: 'red', source: 'controlplane' },
    { id: 'b', severity: 'yellow', source: 'resource' },
    { id: 'c', severity: 'red', source: 'resource' },
    { id: 'd', severity: 'yellow' },
  ]

  it('returns everything for an empty filter', () => {
    expect(filterAlerts(items).map((a) => a.id)).toEqual(['a', 'b', 'c', 'd'])
    expect(filterAlerts(items, { severity: '', source: '' })).toHaveLength(4)
    expect(filterAlerts(null)).toEqual([])
  })

  it('filters by severity, by source, and by both', () => {
    expect(filterAlerts(items, { severity: 'red' }).map((a) => a.id)).toEqual(['a', 'c'])
    expect(filterAlerts(items, { source: 'resource' }).map((a) => a.id)).toEqual(['b', 'c'])
    expect(filterAlerts(items, { severity: 'red', source: 'resource' }).map((a) => a.id)).toEqual(['c'])
    expect(filterAlerts(items, { severity: 'red', source: 'nowhere' })).toEqual([])
  })

  it('treats a missing source as controlplane', () => {
    expect(filterAlerts(items, { source: 'controlplane' }).map((a) => a.id)).toEqual(['a', 'd'])
  })

  it('lists only the sources present, known ones first', () => {
    expect(alertSources(items)).toEqual([
      { value: 'controlplane', label: '平台依赖' },
      { value: 'resource', label: '资源' },
    ])
    expect(alertSources([{ source: 'zeta' }, { source: 'resource' }, { source: 'alpha' }]).map((s) => s.value))
      .toEqual(['resource', 'alpha', 'zeta'])
    expect(alertSources([])).toEqual([])
  })

  it('counts by severity', () => {
    expect(countBySeverity(items)).toEqual({ red: 2, yellow: 2 })
    expect(countBySeverity([{ severity: 'info' }])).toEqual({ red: 0, yellow: 0 })
    expect(countBySeverity(undefined)).toEqual({ red: 0, yellow: 0 })
  })
})

describe('linkAllowed', () => {
  const router = testRouter()

  it('allows a known route the user holds the capability for', () => {
    expect(linkAllowed(router, '/provisioning', capsOf('provisioning.read'))).toBe(true)
    expect(linkAllowed(router, '/open', capsOf())).toBe(true) // a route without caps is open
  })

  it('keeps the query string of the catalog price link', () => {
    expect(linkAllowed(router, '/catalog?pricing=sku-1', capsOf('sku.read'))).toBe(true)
  })

  it('refuses a link the user cannot open', () => {
    expect(linkAllowed(router, '/provisioning', capsOf('sku.read'))).toBe(false)
    expect(linkAllowed(router, '/compute/pools', capsOf())).toBe(false)
  })

  it('refuses links that do not resolve to a page', () => {
    expect(linkAllowed(router, '/orders', capsOf('order.read'))).toBe(false)
    expect(linkAllowed(router, '', capsOf())).toBe(false)
    expect(linkAllowed(router, undefined, capsOf())).toBe(false)
    expect(linkAllowed(router, 'https://example.com/health', capsOf('health.read'))).toBe(false)
    expect(linkAllowed(router, '//example.com', capsOf())).toBe(false)
  })
})

describe('todoRows', () => {
  const router = testRouter()
  const todos = [
    { id: 'todo:provisioning', text: '2 个开通失败', link: '/provisioning', severity: 'red' },
    { id: 'todo:kyc', text: '3 份实名待审', link: '/kyc-review', severity: 'yellow' },
    { text: '无链接待办' },
  ]

  it('links what the user can open and degrades the rest to plain text', () => {
    const rows = todoRows(todos, router, capsOf('provisioning.read'))
    expect(rows).toEqual([
      { key: 'todo:provisioning', text: '2 个开通失败', to: '/provisioning', tone: 'tone-danger' },
      { key: 'todo:kyc', text: '3 份实名待审', to: null, tone: 'tone-warn' },
      { key: '无链接待办', text: '无链接待办', to: null, tone: '' },
    ])
  })

  it('never points a platform todo at the tenant-only order page', () => {
    const rows = todoRows([{ id: 'todo:x', text: '订单', link: '/orders' }], router, capsOf('order.read'))
    expect(rows[0].to).toBeNull()
  })

  it('is empty for no todos', () => {
    expect(todoRows(undefined, router, capsOf())).toEqual([])
  })
})

describe('formatSince', () => {
  it('formats a timestamp and tolerates bad input', () => {
    expect(formatSince('')).toBe('—')
    expect(formatSince(undefined)).toBe('—')
    expect(formatSince('not a date')).toBe('not a date')
    expect(formatSince('2026-11-13T08:05:00Z')).toMatch(/^2026-11-1[34] \d{2}:\d{2}$/)
  })
})

describe('episode and silence', () => {
  const now = Date.parse('2026-11-18T02:00:00Z')

  it('counts only a positive integer and treats silence as active until the deadline', () => {
    expect(episodeCount({})).toBe(0)
    expect(episodeCount({ count: 0 })).toBe(0)
    expect(episodeCount({ count: 2 })).toBe(2)
    expect(episodeCount({ count: 1.5 })).toBe(0)
    expect(silenceActive({ silence_until: '2026-11-18T03:00:00Z' }, now)).toBe(true)
    expect(silenceActive({ silence_until: '2026-11-18T02:00:00Z' }, now)).toBe(false)
    expect(silenceActive({ silence_until: '2026-11-18T01:00:00Z' }, now)).toBe(false)
    expect(silenceActive({}, now)).toBe(false)
  })
})

describe('capacityTone', () => {
  it('turns red at the server limit, amber within ten points of it', () => {
    expect(capacityTone(89, 90)).toBe('warn')
    expect(capacityTone(90, 90)).toBe('danger')
    expect(capacityTone(79, 90)).toBe('')
    expect(capacityTone(80, 90)).toBe('warn')
  })

  it('follows a changed limit instead of a hard-coded 90', () => {
    expect(capacityTone(85, 95)).toBe('warn')
    expect(capacityTone(85, 85)).toBe('danger')
    expect(capacityTone(60, 70)).toBe('warn')
  })

  it('falls back to 90 when the server does not report a limit', () => {
    expect(capacityTone(90, undefined)).toBe('danger')
    expect(capacityTone(50, 0)).toBe('')
  })
})
