import { describe, expect, it, vi } from 'vitest'
import { usePagedList } from './usePagedList'

// fetchRange is what the CSV export walks: one page of the same list for a
// creation-time window, under the table's own search, sort and filters, without
// touching what the table shows.
const rows = Array.from({ length: 250 }, (_, i) => ({ id: i + 1, name: `t-${i + 1}` }))
const backend = () => vi.fn(async (p) => {
  const start = (p.page - 1) * p.page_size
  return { items: rows.slice(start, start + p.page_size), total: rows.length, page: p.page, page_size: p.page_size }
})

describe('usePagedList.fetchRange', () => {
  it('asks the fetcher for the page given, with the window', async () => {
    const fetcher = backend()
    const list = usePagedList(fetcher)
    const out = await list.fetchRange({ page: 3, pageSize: 100, from: '2026-11-04T00:00:00.000Z', to: '2026-11-06T00:00:00.000Z' })
    expect(fetcher).toHaveBeenCalledWith({ page: 3, page_size: 100, from: '2026-11-04T00:00:00.000Z', to: '2026-11-06T00:00:00.000Z' })
    expect(out.items).toHaveLength(50)
    expect(out.total).toBe(250)
  })

  it('keeps the table search, sort and filters but not its page', async () => {
    const fetcher = backend()
    const list = usePagedList(fetcher, { filters: { status: 'open', bill_no: '' } })
    list.q = 'acme'
    list.sort = 'name'
    list.order = 'desc'
    list.page = 4
    await list.fetchRange({ page: 1, pageSize: 100 })
    expect(fetcher).toHaveBeenCalledWith({ status: 'open', page: 1, page_size: 100, q: 'acme', sort: 'name', order: 'desc' })
  })

  it('leaves the window out when there is none', async () => {
    const fetcher = backend()
    const list = usePagedList(fetcher)
    await list.fetchRange({ page: 1, pageSize: 100 })
    const sent = fetcher.mock.calls[0][0]
    expect('from' in sent).toBe(false)
    expect('to' in sent).toBe(false)
  })

  it('defaults to page 1 and the list page size, and caps the size at 100', async () => {
    const fetcher = backend()
    const list = usePagedList(fetcher, { pageSize: 50 })
    await list.fetchRange()
    expect(fetcher.mock.calls[0][0]).toEqual({ page: 1, page_size: 50 })
    await list.fetchRange({ page: 2, pageSize: 5000 })
    expect(fetcher.mock.calls[1][0]).toEqual({ page: 2, page_size: 100 })
  })

  it('does not change the table: rows, page, total, loading and error stay as they were', async () => {
    const fetcher = backend()
    const list = usePagedList(fetcher)
    await list.load()
    const before = { items: list.items, page: list.page, total: list.total, loaded: list.loaded }
    await list.fetchRange({ page: 2, pageSize: 100 })
    expect(list.items).toBe(before.items)
    expect(list.page).toBe(before.page)
    expect(list.total).toBe(before.total)
    expect(list.loaded).toBe(before.loaded)
    expect(list.loading).toBe(false)
    expect(list.error).toBe('')
  })

  it('does not cancel a table load that is under way', async () => {
    let finish
    const fetcher = vi.fn((p) => (p.page === 1 && !finish
      ? new Promise((resolve) => { finish = () => resolve({ items: rows.slice(0, 20), total: 250, page: 1, page_size: 20 }) })
      : Promise.resolve({ items: [], total: 250 })))
    const list = usePagedList(fetcher)
    const loading = list.load()
    await list.fetchRange({ page: 2, pageSize: 100 })
    finish()
    await loading
    expect(list.items).toHaveLength(20) // the table's own answer was not dropped as stale
  })

  it('lets a failure through to the caller and does not put it on the table', async () => {
    const list = usePagedList(async () => { throw new Error('boom') })
    await expect(list.fetchRange({ page: 1 })).rejects.toThrow('boom')
    expect(list.error).toBe('')
  })
})
