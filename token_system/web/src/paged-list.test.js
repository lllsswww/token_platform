import { describe, expect, it } from 'vitest'
import { lastPage, listParams, nextSort, normalizePage, pagerState, sortKeyOf, visibleColumns } from './paged-list'

describe('pagerState', () => {
  it('first page of several', () => {
    expect(pagerState({ page: 1, total: 45, pageSize: 20 })).toMatchObject({
      page: 1, pages: 3, total: 45, from: 1, to: 20, hasPrev: false, hasNext: true,
    })
  })

  it('last page is partial and has no next', () => {
    expect(pagerState({ page: 3, total: 45, pageSize: 20 })).toMatchObject({
      page: 3, pages: 3, from: 41, to: 45, hasPrev: true, hasNext: false,
    })
  })

  it('a middle page has both', () => {
    const s = pagerState({ page: 2, total: 45, pageSize: 20 })
    expect(s.hasPrev).toBe(true)
    expect(s.hasNext).toBe(true)
  })

  it('total 0 is one empty page: nothing to go to, range 0-0', () => {
    expect(pagerState({ page: 1, total: 0, pageSize: 20 })).toMatchObject({
      page: 1, pages: 1, total: 0, from: 0, to: 0, hasPrev: false, hasNext: false,
    })
  })

  it('an exact multiple does not invent an extra page', () => {
    expect(pagerState({ page: 2, total: 40, pageSize: 20 })).toMatchObject({ pages: 2, from: 21, to: 40, hasNext: false })
    expect(pagerState({ page: 1, total: 20, pageSize: 20 })).toMatchObject({ pages: 1, hasNext: false })
    expect(pagerState({ page: 1, total: 21, pageSize: 20 })).toMatchObject({ pages: 2, hasNext: true })
  })

  it('a stale page past the end is clamped to the last page, never "page 7 / 3"', () => {
    expect(pagerState({ page: 7, total: 45, pageSize: 20 }).page).toBe(3)
    expect(pagerState({ page: 0, total: 45, pageSize: 20 }).page).toBe(1)
    expect(pagerState({ page: -4, total: 45, pageSize: 20 }).page).toBe(1)
    expect(pagerState({ page: 5, total: 0, pageSize: 20 }).page).toBe(1)
  })

  it('garbage input falls back to safe defaults', () => {
    expect(pagerState({ page: 'x', total: 'y', pageSize: 0 })).toMatchObject({ page: 1, pages: 1, total: 0 })
    expect(pagerState()).toMatchObject({ page: 1, pages: 1, total: 0, pageSize: 20 })
  })

  it('lastPage', () => {
    expect(lastPage(45, 20)).toBe(3)
    expect(lastPage(0, 20)).toBe(1)
    expect(lastPage(20, 20)).toBe(1)
  })
})

describe('nextSort', () => {
  it('cycles asc, desc, back to the default order', () => {
    let s = { sort: '', order: '' }
    s = nextSort(s, 'name')
    expect(s).toEqual({ sort: 'name', order: 'asc' })
    s = nextSort(s, 'name')
    expect(s).toEqual({ sort: 'name', order: 'desc' })
    s = nextSort(s, 'name')
    expect(s).toEqual({ sort: '', order: '' })
  })

  it('another column starts ascending', () => {
    expect(nextSort({ sort: 'name', order: 'desc' }, 'status')).toEqual({ sort: 'status', order: 'asc' })
  })

  it('tolerates a missing current value', () => {
    expect(nextSort(undefined, 'name')).toEqual({ sort: 'name', order: 'asc' })
  })
})

describe('listParams', () => {
  it('always sends page and page_size, nothing else when nothing is set', () => {
    expect(listParams()).toEqual({ page: 1, page_size: 20 })
  })

  it('trims q, drops an empty one, and only sends order with a sort', () => {
    expect(listParams({ q: '  acme ' }).q).toBe('acme')
    expect('q' in listParams({ q: '   ' })).toBe(false)
    expect('order' in listParams({ order: 'desc' })).toBe(false)
    expect(listParams({ sort: 'name', order: 'desc' })).toMatchObject({ sort: 'name', order: 'desc' })
    expect(listParams({ sort: 'name', order: 'sideways' }).order).toBe('asc')
  })

  it('leaves out empty filters but keeps real ones', () => {
    const p = listParams({ filters: { status: '', bill_no: 'B-1', tenant: null, other: undefined, zero: 0 } })
    expect(p).toMatchObject({ bill_no: 'B-1', zero: 0 })
    expect('status' in p).toBe(false)
    expect('tenant' in p).toBe(false)
    expect('other' in p).toBe(false)
  })

  it('caps the page size at the backend limit and floors page at 1', () => {
    expect(listParams({ pageSize: 500 }).page_size).toBe(100)
    expect(listParams({ pageSize: 0 }).page_size).toBe(1)
    expect(listParams({ page: 0 }).page).toBe(1)
    expect(listParams({ page: '3' }).page).toBe(3)
  })

  it('a filter cannot override the paging keys', () => {
    const p = listParams({ page: 2, filters: { page: 9, page_size: 1000 } })
    expect(p.page).toBe(2)
    expect(p.page_size).toBe(20)
  })
})

describe('normalizePage', () => {
  it('reads a paged answer', () => {
    expect(normalizePage({ items: [{ id: 1 }], total: 41, page: 2, page_size: 20 })).toEqual({ items: [{ id: 1 }], total: 41, pageSize: 20 })
  })

  it('an unpaged answer is one page with every row', () => {
    expect(normalizePage({ items: [1, 2, 3] })).toMatchObject({ total: 3 })
    expect(normalizePage([1, 2])).toMatchObject({ items: [1, 2], total: 2 })
  })

  it('missing or broken parts become empty, never throw', () => {
    expect(normalizePage(null)).toEqual({ items: [], total: 0, pageSize: 20 })
    expect(normalizePage({ items: 'x', total: 'many' })).toMatchObject({ items: [], total: 0 })
    expect(normalizePage({ items: [], total: null })).toMatchObject({ total: 0 })
  })

  it('uses the page size the server applied (it may clamp), else the requested one', () => {
    expect(normalizePage({ items: [], total: 0, page_size: 100 }, { pageSize: 500 }).pageSize).toBe(100)
    expect(normalizePage({ items: [], total: 0 }, { pageSize: 50 }).pageSize).toBe(50)
  })
})

describe('columns', () => {
  const cols = [{ key: 'a' }, { key: 'b', optional: true }, { key: 'c', optional: true }]

  it('hides optional columns only', () => {
    expect(visibleColumns(cols, new Set(['b'])).map((c) => c.key)).toEqual(['a', 'c'])
    expect(visibleColumns(cols, ['a', 'b', 'c']).map((c) => c.key)).toEqual(['a'])
    expect(visibleColumns(cols, undefined).map((c) => c.key)).toEqual(['a', 'b', 'c'])
  })

  it('sortKeyOf is empty unless the column is sortable', () => {
    expect(sortKeyOf({ key: 'x' })).toBe('')
    expect(sortKeyOf({ key: 'x', sortable: true })).toBe('x')
    expect(sortKeyOf({ key: 'x', sortable: true, sortKey: 'pool' })).toBe('pool')
    expect(sortKeyOf(null)).toBe('')
  })
})
