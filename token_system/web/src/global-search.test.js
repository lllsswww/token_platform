import { afterEach, describe, expect, it } from 'vitest'
import {
  looksLikeRequestID, matchSKUs, moveSelection, rankPages, requestResult, scorePage, skuResult, tenantResult,
} from './global-search'
import { closeSearch, installSearchShortcut, searchState, toggleSearch } from './composables/useGlobalSearch'
import { registry } from './ui-registry'

const pages = [
  { path: '/tenants', name: '租户', group: '租户与账户', blurb: '一个租户可以有多把 API Key。', menu: true },
  { path: '/tokens', name: 'API Key', portalName: 'API 密钥', group: '租户与账户', portalGroup: '账户管理', blurb: '签发、冻结。', menu: true },
  { path: '/catalog', name: '商品管理', portalName: '商品广场', group: '商品与定价', blurb: '套餐、单品。', menu: true },
  { path: '/prices', name: '价格总览', group: '商品与定价', blurb: '商品价在商品管理里定价。', menu: true },
  { path: '/orders', name: '订单', group: '计量与计费', blurb: '到这里支付。', menu: false },
]

describe('looksLikeRequestID', () => {
  it('accepts the shapes the server issues and rejects ordinary words', () => {
    expect(looksLikeRequestID('3f2b8c1e-5d4a-4c1b-9e7f-0a1b2c3d4e5f')).toBe(true)
    expect(looksLikeRequestID('req_20261116_abcdef')).toBe(true)
    expect(looksLikeRequestID('  req-12345678  ')).toBe(true)
    expect(looksLikeRequestID('tenants')).toBe(false) // a word, even a long one
    expect(looksLikeRequestID('computeinventory')).toBe(false)
    expect(looksLikeRequestID('abc-12')).toBe(false) // too short
    expect(looksLikeRequestID('has space-12345678')).toBe(false)
    expect(looksLikeRequestID('')).toBe(false)
    expect(looksLikeRequestID(null)).toBe(false)
  })
})

describe('page ranking', () => {
  it('scores exact, prefix, contains, path, group and blurb in that order', () => {
    const p = pages[2]
    expect(scorePage(p, '商品管理')).toBe(100)
    expect(scorePage(p, '商品')).toBe(80)
    expect(scorePage(p, '管理')).toBe(60)
    expect(scorePage(p, 'catalog')).toBe(40)
    expect(scorePage(p, '定价')).toBe(30) // group "商品与定价"
    expect(scorePage(p, '单品')).toBe(10) // blurb only
    expect(scorePage(p, '不存在')).toBe(0)
  })

  it('is case-insensitive', () => {
    expect(scorePage(pages[1], 'api key')).toBe(100)
    expect(scorePage(pages[1], 'API')).toBe(80)
  })

  it('puts the better match first and keeps menu order for ties', () => {
    const r = rankPages('商品', pages)
    expect(r.map((x) => x.to)).toEqual(['/catalog', '/prices'])
    expect(rankPages('租户', pages).map((x) => x.to)).toEqual(['/tenants', '/tokens'])
  })

  it('the portal sees the portal names', () => {
    const r = rankPages('商品广场', pages, { portal: true })
    expect(r.map((x) => x.to)).toEqual(['/catalog'])
    expect(r[0].title).toBe('商品广场')
    expect(rankPages('商品广场', pages).map((x) => x.to)).not.toContain('/catalog') // the console calls it 商品管理
  })

  it('an empty query lists the menu pages (not the hidden ones), capped', () => {
    const r = rankPages('', pages)
    expect(r.map((x) => x.to)).toEqual(['/tenants', '/tokens', '/catalog', '/prices'])
    expect(rankPages('', pages, { limit: 2 })).toHaveLength(2)
  })

  it('a hidden page can still be found by name', () => {
    expect(rankPages('订单', pages).map((x) => x.to)).toEqual(['/orders'])
  })

  it('every page of the real registry can be found by its own name', () => {
    for (const page of registry) {
      const hit = rankPages(page.name, registry, { limit: 50 }).map((x) => x.to)
      expect(hit, page.path).toContain(page.path)
    }
  })
})

describe('result builders', () => {
  it('a tenant opens the tenant list searched by name', () => {
    expect(tenantResult({ id: 7, name: 'Acme' })).toMatchObject({ kind: 'tenant', title: 'Acme', to: { path: '/tenants', query: { q: 'Acme' } } })
    expect(tenantResult({ id: 7 }).title).toBe('#7')
    expect(tenantResult({ id: 7, name: 'A', status: 'suspended' }).sub).toContain('suspended')
  })

  it('a SKU opens the shelf filtered by its code, with the off-sale filter when it is off the shelf', () => {
    expect(skuResult({ id: 1, sku_code: 'gpu-1', name: 'GPU', status: 'on_sale' }).to).toEqual({ path: '/catalog', query: { q: 'gpu-1' } })
    const off = skuResult({ id: 2, sku_code: 'old', name: 'Old', status: 'off_sale' })
    expect(off.to).toEqual({ path: '/catalog', query: { q: 'old', status: 'off_sale' } })
    expect(off.sub).toContain('已下架')
  })

  it('a request id opens the trace page with it', () => {
    expect(requestResult('req-12345678').to).toEqual({ path: '/traces', query: { request_id: 'req-12345678' } })
  })

  it('matchSKUs matches code or name, skips token SKUs and caps the list', () => {
    const skus = [
      { sku_code: 'gpu-a100', name: 'A100 实例', resource_type: 'compute' },
      { sku_code: 'sto-1', name: 'GPU 存储', resource_type: 'storage' },
      { sku_code: 'tok-gpu', name: 'GPU token', resource_type: 'token' },
      { sku_code: 'net-1', name: 'Net', resource_type: 'network' },
    ]
    expect(matchSKUs(skus, 'GPU').map((s) => s.sku_code)).toEqual(['gpu-a100', 'sto-1'])
    expect(matchSKUs(skus, 'net-1')).toHaveLength(1)
    expect(matchSKUs(skus, 'gpu', 1)).toHaveLength(1)
    expect(matchSKUs(skus, '')).toEqual([])
    expect(matchSKUs(null, 'x')).toEqual([])
  })
})

describe('moveSelection', () => {
  it('wraps around both ends and copes with an empty list', () => {
    expect(moveSelection(0, 1, 3)).toBe(1)
    expect(moveSelection(2, 1, 3)).toBe(0)
    expect(moveSelection(0, -1, 3)).toBe(2)
    expect(moveSelection(-1, 1, 3)).toBe(0)
    expect(moveSelection(-1, -1, 3)).toBe(2)
    expect(moveSelection(0, 1, 0)).toBe(-1)
  })
})

describe('Ctrl+K shortcut', () => {
  let off
  afterEach(() => {
    off?.()
    closeSearch()
  })

  function press(init) {
    const ev = new KeyboardEvent('keydown', { bubbles: true, cancelable: true, ...init })
    window.dispatchEvent(ev)
    return ev
  }

  it('toggles the search and takes the key away from the browser', () => {
    off = installSearchShortcut(() => true)
    const ev = press({ key: 'k', ctrlKey: true })
    expect(searchState.open).toBe(true)
    expect(ev.defaultPrevented).toBe(true)
    press({ key: 'K', ctrlKey: true })
    expect(searchState.open).toBe(false)
    press({ key: 'k', metaKey: true })
    expect(searchState.open).toBe(true)
  })

  it('ignores other keys and combinations', () => {
    off = installSearchShortcut(() => true)
    press({ key: 'k' })
    press({ key: 'j', ctrlKey: true })
    press({ key: 'k', ctrlKey: true, shiftKey: true })
    press({ key: 'k', ctrlKey: true, altKey: true })
    expect(searchState.open).toBe(false)
  })

  it('does nothing (and leaves the key alone) when not signed in', () => {
    off = installSearchShortcut(() => false)
    const ev = press({ key: 'k', ctrlKey: true })
    expect(searchState.open).toBe(false)
    expect(ev.defaultPrevented).toBe(false)
  })

  it('stops listening once removed', () => {
    off = installSearchShortcut(() => true)
    off()
    off = null
    press({ key: 'k', ctrlKey: true })
    expect(searchState.open).toBe(false)
    toggleSearch()
    expect(searchState.open).toBe(true)
  })
})
