import { describe, expect, it, vi } from 'vitest'
import { usePagedList } from './usePagedList'
import { abortRouteRequests, request } from '../api'

function deferred() {
  let resolve
  let reject
  const promise = new Promise((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

// a backend double that serves `all` rows the way the paged endpoints do
function backend(all) {
  return vi.fn(async (p) => {
    let rows = all
    if (p.q) rows = rows.filter((r) => r.name.includes(p.q))
    if (p.status) rows = rows.filter((r) => r.status === p.status)
    if (p.sort) {
      rows = [...rows].sort((a, b) => (a[p.sort] < b[p.sort] ? -1 : 1) * (p.order === 'desc' ? -1 : 1))
    }
    const start = (p.page - 1) * p.page_size
    return { items: rows.slice(start, start + p.page_size), total: rows.length, page: p.page, page_size: p.page_size }
  })
}

const rows = Array.from({ length: 45 }, (_, i) => ({ id: i + 1, name: `t-${String(i + 1).padStart(2, '0')}`, status: i % 2 ? 'off' : 'on' }))

describe('usePagedList', () => {
  it('first load asks for page 1 with the default size and fills the state', async () => {
    const fetcher = backend(rows)
    const list = usePagedList(fetcher)
    expect(list.loaded).toBe(false)
    await list.load()
    expect(fetcher).toHaveBeenCalledWith({ page: 1, page_size: 20 })
    expect(list.items).toHaveLength(20)
    expect(list.total).toBe(45)
    expect(list.loaded).toBe(true)
    expect(list.loading).toBe(false)
    expect(list.error).toBe('')
    expect(list.pager.pages).toBe(3)
  })

  it('goPage walks the pages, clamps, and does not refetch the current page', async () => {
    const fetcher = backend(rows)
    const list = usePagedList(fetcher)
    await list.load()
    await list.goPage(2)
    expect(fetcher).toHaveBeenLastCalledWith({ page: 2, page_size: 20 })
    expect(list.items[0].id).toBe(21)
    await list.goPage(3)
    expect(list.items).toHaveLength(5)
    await list.goPage(99)
    expect(list.page).toBe(3)
    expect(fetcher).toHaveBeenCalledTimes(3)
    await list.goPage(-5)
    expect(list.page).toBe(1)
  })

  it('search goes back to page 1, trims, sends q, and repeating it does nothing', async () => {
    const fetcher = backend(rows)
    const list = usePagedList(fetcher)
    await list.load()
    await list.goPage(3)
    await list.search('  t-1 ')
    expect(list.page).toBe(1)
    expect(list.q).toBe('t-1')
    expect(fetcher).toHaveBeenLastCalledWith({ page: 1, page_size: 20, q: 't-1' })
    expect(list.total).toBe(10)
    const calls = fetcher.mock.calls.length
    await list.search('t-1')
    expect(fetcher.mock.calls.length).toBe(calls)
    await list.search('')
    expect(list.total).toBe(45)
  })

  it('sortBy cycles asc, desc, default and returns to page 1', async () => {
    const fetcher = backend(rows)
    const list = usePagedList(fetcher)
    await list.load()
    await list.goPage(2)
    await list.sortBy('name')
    expect(fetcher).toHaveBeenLastCalledWith({ page: 1, page_size: 20, sort: 'name', order: 'asc' })
    await list.sortBy('name')
    expect(fetcher).toHaveBeenLastCalledWith({ page: 1, page_size: 20, sort: 'name', order: 'desc' })
    expect(list.items[0].name).toBe('t-45')
    await list.sortBy('name')
    expect(fetcher).toHaveBeenLastCalledWith({ page: 1, page_size: 20 })
  })

  it('sortBy also takes {sort, order} from an event', async () => {
    const fetcher = backend(rows)
    const list = usePagedList(fetcher)
    await list.sortBy({ sort: 'status', order: 'desc' })
    expect(fetcher).toHaveBeenLastCalledWith({ page: 1, page_size: 20, sort: 'status', order: 'desc' })
  })

  it('filters are sent, empty ones are not, refilter goes to page 1, reset clears everything', async () => {
    const fetcher = backend(rows)
    const list = usePagedList(fetcher, { filters: { status: '' }, isFiltered: (f) => f.status !== '' })
    await list.load()
    expect(list.filtered).toBe(false)
    await list.goPage(2)
    list.filters.status = 'on'
    await list.refilter()
    expect(fetcher).toHaveBeenLastCalledWith({ page: 1, page_size: 20, status: 'on' })
    expect(list.total).toBe(23)
    expect(list.filtered).toBe(true)
    await list.search('t-0')
    await list.sortBy('name')
    await list.reset()
    expect(fetcher).toHaveBeenLastCalledWith({ page: 1, page_size: 20 })
    expect(list.q).toBe('')
    expect(list.sort).toBe('')
    expect(list.filters.status).toBe('')
    expect(list.filtered).toBe(false)
  })

  it('a search alone counts as filtered (so the empty text says "no match")', async () => {
    const list = usePagedList(backend(rows))
    await list.search('zzz')
    expect(list.filtered).toBe(true)
    expect(list.items).toEqual([])
    expect(list.total).toBe(0)
    expect(list.loaded).toBe(true)
  })

  it('an answer to a request that was replaced is dropped', async () => {
    const slow = deferred()
    const fast = deferred()
    const answers = [slow, fast]
    const list = usePagedList(() => answers.shift().promise)
    const first = list.load()
    const second = list.load()
    fast.resolve({ items: [{ id: 2 }], total: 1 })
    await second
    expect(list.items).toEqual([{ id: 2 }])
    slow.resolve({ items: [{ id: 1 }, { id: 9 }], total: 2 })
    await first
    expect(list.items).toEqual([{ id: 2 }])
    expect(list.total).toBe(1)
    expect(list.loading).toBe(false)
  })

  it('loading is true while a request is out', async () => {
    const d = deferred()
    const list = usePagedList(() => d.promise)
    const p = list.load()
    expect(list.loading).toBe(true)
    d.resolve({ items: [], total: 0 })
    await p
    expect(list.loading).toBe(false)
  })

  it('an error is kept as a message, the old rows stay, and a retry clears it', async () => {
    let fail = false
    const list = usePagedList(async () => {
      if (fail) throw new Error('boom')
      return { items: [{ id: 1 }], total: 1 }
    })
    await list.load()
    fail = true
    await list.reload()
    expect(list.error).toBe('boom')
    expect(list.items).toEqual([{ id: 1 }])
    expect(list.loading).toBe(false)
    fail = false
    await list.reload()
    expect(list.error).toBe('')
  })

  it('an error on the very first load leaves loaded false', async () => {
    const list = usePagedList(async () => { throw new Error('down') })
    await list.load()
    expect(list.error).toBe('down')
    expect(list.loaded).toBe(false)
  })

  it('a request cancelled by a route change is not an error', async () => {
    const aborted = Object.assign(new Error('aborted'), { aborted: true, cancelled: true })
    const list = usePagedList(async () => { throw aborted })
    await list.load()
    expect(list.error).toBe('')
    expect(list.loading).toBe(false)
  })

  it('when the last row of the last page goes away, the page before it is shown', async () => {
    const data = rows.slice(0, 21) // 2 pages, the second has one row
    const fetcher = backend(data)
    const list = usePagedList(fetcher)
    await list.load()
    await list.goPage(2)
    expect(list.items).toHaveLength(1)
    data.pop() // the row is deleted
    await list.reload()
    expect(list.page).toBe(1)
    expect(list.items).toHaveLength(20)
    expect(list.total).toBe(20)
  })

  it('an emptied list stays on page 1 and shows empty', async () => {
    const data = [{ id: 1, name: 'only', status: 'on' }]
    const list = usePagedList(backend(data))
    await list.load()
    data.pop()
    await list.reload()
    expect(list.items).toEqual([])
    expect(list.page).toBe(1)
    expect(list.loaded).toBe(true)
  })

  it('an unpaged answer (no total) shows as one page', async () => {
    const list = usePagedList(async () => ({ items: [{ id: 1 }, { id: 2 }] }))
    await list.load()
    expect(list.total).toBe(2)
    expect(list.pager.pages).toBe(1)
  })

  it('bind carries what DataTable needs', async () => {
    const list = usePagedList(backend(rows))
    await list.load()
    expect(Object.keys(list.bind).sort()).toEqual(
      ['error', 'filtered', 'loaded', 'loading', 'order', 'page', 'pageSize', 'q', 'rows', 'sort', 'total'],
    )
    expect(list.bind.rows).toHaveLength(20)
    expect(list.bind.total).toBe(45)
  })

  it('uses the page size the server applied', async () => {
    const list = usePagedList(async () => ({ items: [], total: 0, page_size: 100 }), { pageSize: 500 })
    await list.load()
    expect(list.pageSize).toBe(100)
  })
})

describe('usePagedList with the real request layer', () => {
  it('a route change cancels the page in flight: no error, no loading left behind', async () => {
    vi.stubGlobal('fetch', (_url, init) => new Promise((_resolve, reject) => {
      init.signal.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')))
    }))
    try {
      const list = usePagedList((p) => request(`/api/v1/tenants?page=${p.page}`))
      const loading = list.load()
      expect(list.loading).toBe(true)
      abortRouteRequests()
      await loading
      expect(list.error).toBe('')
      expect(list.loading).toBe(false)
      expect(list.loaded).toBe(false)
    } finally {
      vi.unstubAllGlobals()
    }
  })
})
