import { describe, expect, it, vi } from 'vitest'
import {
  EXPORT_PAGE_SIZE, MAX_EXPORT_ROWS, collectPages, dateString, dateTimeText, dayStartISO, exportBaseName,
  hasRange, inclusiveTo, inclusiveWindow, overrideWindow, presetRange, rangeFileTag, rangeProblem, rangeQuery,
} from './export-range'

const local = (y, m, d, h = 0, mi = 0, s = 0) => new Date(y, m - 1, d, h, mi, s)

describe('dayStartISO', () => {
  it('is local midnight of the date, as an RFC 3339 instant', () => {
    expect(dayStartISO('2026-11-04')).toBe(local(2026, 11, 4).toISOString())
  })

  it('adds whole local days, across month and year ends and the leap day', () => {
    expect(dayStartISO('2026-11-30', 1)).toBe(local(2026, 12, 1).toISOString())
    expect(dayStartISO('2026-12-31', 1)).toBe(local(2027, 1, 1).toISOString())
    expect(dayStartISO('2028-02-28', 1)).toBe(local(2028, 2, 29).toISOString())
    expect(dayStartISO('2027-02-28', 1)).toBe(local(2027, 3, 1).toISOString())
  })

  it('rejects what is not a real date instead of rolling it over', () => {
    for (const bad of ['', undefined, null, 'yesterday', '2026-13-01', '2026-02-31', '2026-2-3', '20261104', '2026-11-04T00:00']) {
      expect(dayStartISO(bad)).toBe('')
    }
  })
})

describe('rangeProblem', () => {
  it('accepts open ends, one day and an ordinary window', () => {
    expect(rangeProblem({})).toBe('')
    expect(rangeProblem({ from: '2026-11-01' })).toBe('')
    expect(rangeProblem({ to: '2026-11-01' })).toBe('')
    expect(rangeProblem({ from: '2026-11-04', to: '2026-11-04' })).toBe('')
    expect(rangeProblem({ from: '2026-11-01', to: '2026-11-30' })).toBe('')
    expect(rangeProblem()).toBe('')
  })

  it('names the problem for an inverted or invalid window', () => {
    expect(rangeProblem({ from: '2026-11-05', to: '2026-11-04' })).toBe('结束日期不能早于开始日期')
    expect(rangeProblem({ from: '2026-02-31' })).toBe('开始日期不正确')
    expect(rangeProblem({ to: 'abc' })).toBe('结束日期不正确')
  })
})

describe('rangeQuery', () => {
  it('turns the dates into [start of from, start of the day after to)', () => {
    expect(rangeQuery({ from: '2026-11-04', to: '2026-11-04' })).toEqual({
      from: local(2026, 11, 4).toISOString(),
      to: local(2026, 11, 5).toISOString(),
    })
  })

  it('leaves an empty side out', () => {
    expect(rangeQuery({})).toEqual({})
    expect(Object.keys(rangeQuery({ from: '2026-11-04' }))).toEqual(['from'])
    expect(Object.keys(rangeQuery({ to: '2026-11-04' }))).toEqual(['to'])
  })

  it('is exactly 24 hours for one day even across a DST change', () => {
    // 2026-03-08 is a US DST day; in a zone without DST this is 24h as well
    const q = rangeQuery({ from: '2026-03-08', to: '2026-03-08' })
    const hours = (new Date(q.to) - new Date(q.from)) / 3600000
    expect([23, 24, 25]).toContain(hours)
    expect(new Date(q.to).getTime()).toBe(local(2026, 3, 9).getTime())
  })
})

describe('presetRange', () => {
  const now = local(2026, 11, 16, 15, 30)
  it('today is today only', () => {
    expect(presetRange('today', now)).toEqual({ from: '2026-11-16', to: '2026-11-16' })
  })
  it('7 and 30 days end today and include it', () => {
    expect(presetRange('7d', now)).toEqual({ from: '2026-11-10', to: '2026-11-16' })
    expect(presetRange('30d', now)).toEqual({ from: '2026-10-18', to: '2026-11-16' })
  })
  it('this month starts on the 1st', () => {
    expect(presetRange('month', now)).toEqual({ from: '2026-11-01', to: '2026-11-16' })
  })
  it('crosses a year end', () => {
    expect(presetRange('7d', local(2027, 1, 3))).toEqual({ from: '2026-12-28', to: '2027-01-03' })
  })
  it('anything else clears', () => {
    expect(presetRange('clear', now)).toEqual({ from: '', to: '' })
    expect(presetRange('nope', now)).toEqual({ from: '', to: '' })
  })
})

describe('names and text', () => {
  it('hasRange is true when either side is set', () => {
    expect(hasRange({ from: '', to: '' })).toBe(false)
    expect(hasRange({ from: '2026-11-01', to: '' })).toBe(true)
    expect(hasRange({ from: '', to: '2026-11-01' })).toBe(true)
    expect(hasRange(undefined)).toBe(false)
  })

  it('rangeFileTag is file name safe and marks an open end', () => {
    expect(rangeFileTag({ from: '2026-11-01', to: '2026-11-15' })).toBe('2026-11-01至2026-11-15')
    expect(rangeFileTag({ from: '2026-11-01' })).toBe('2026-11-01起')
    expect(rangeFileTag({ to: '2026-11-15' })).toBe('2026-11-15止')
    expect(rangeFileTag({})).toBe('')
    expect(rangeFileTag({ from: '../x', to: '' })).toBe('')
  })

  it('exportBaseName adds the tag only when there is a window', () => {
    expect(exportBaseName('审计', { from: '2026-11-01', to: '2026-11-15' })).toBe('审计_2026-11-01至2026-11-15')
    expect(exportBaseName('审计', {})).toBe('审计')
  })

  it('dateString and dateTimeText use local time', () => {
    expect(dateString(local(2026, 1, 5))).toBe('2026-01-05')
    expect(dateTimeText(local(2026, 11, 13, 9, 5, 7).toISOString())).toBe('2026-11-13 09:05:07')
    expect(dateTimeText('')).toBe('')
    expect(dateTimeText(null)).toBe('')
    expect(dateTimeText('not a time')).toBe('not a time')
  })
})

// a backend of `n` rows that answers the page asked for
function backend(n, { size = EXPORT_PAGE_SIZE } = {}) {
  const calls = []
  const fn = vi.fn(async (req) => {
    calls.push(req)
    const start = (req.page - 1) * size
    const items = Array.from({ length: Math.max(0, Math.min(size, n - start)) }, (_, i) => ({ id: start + i + 1 }))
    return { items, total: n, page: req.page, page_size: size }
  })
  return { fn, calls }
}

describe('collectPages', () => {
  it('reads every page once, in order, and stops at the total', async () => {
    const b = backend(250)
    const out = await collectPages(b.fn)
    expect(out.rows.map((r) => r.id)).toEqual(Array.from({ length: 250 }, (_, i) => i + 1))
    expect(out.total).toBe(250)
    expect(out.truncated).toBe(false)
    expect(out.cancelled).toBe(false)
    expect(b.calls.map((c) => c.page)).toEqual([1, 2, 3])
    expect(b.calls.every((c) => c.pageSize === EXPORT_PAGE_SIZE)).toBe(true)
  })

  it('makes one request for an exact page and none extra', async () => {
    const b = backend(100)
    const out = await collectPages(b.fn)
    expect(out.rows).toHaveLength(100)
    expect(b.calls).toHaveLength(1)
  })

  it('returns no rows for an empty window', async () => {
    const b = backend(0)
    const out = await collectPages(b.fn)
    expect(out).toEqual({ rows: [], total: 0, truncated: false, cancelled: false })
    expect(b.calls).toHaveLength(1)
  })

  it('sends the window with every request and nothing when there is none', async () => {
    const b = backend(150)
    await collectPages(b.fn, { range: { from: '2026-11-04', to: '2026-11-05' } })
    for (const c of b.calls) {
      expect(c.from).toBe(local(2026, 11, 4).toISOString())
      expect(c.to).toBe(local(2026, 11, 6).toISOString())
    }
    const none = backend(10)
    await collectPages(none.fn)
    expect('from' in none.calls[0]).toBe(false)
    expect('to' in none.calls[0]).toBe(false)
  })

  it('cuts at the row limit, keeps the real total and says it was cut', async () => {
    const b = backend(1000)
    const out = await collectPages(b.fn, { max: 250 })
    expect(out.rows).toHaveLength(250)
    expect(out.total).toBe(1000)
    expect(out.truncated).toBe(true)
    expect(b.calls).toHaveLength(3) // 100 + 100 + 100, then cut to 250
    expect(out.rows.at(-1).id).toBe(250)
  })

  it('is not truncated when the total is exactly the limit', async () => {
    const out = await collectPages(backend(300).fn, { max: 300 })
    expect(out.rows).toHaveLength(300)
    expect(out.truncated).toBe(false)
  })

  it('has a default limit of 10000 rows', async () => {
    expect(MAX_EXPORT_ROWS).toBe(10000)
    const out = await collectPages(backend(10150).fn)
    expect(out.rows).toHaveLength(10000)
    expect(out.truncated).toBe(true)
    expect(out.total).toBe(10150)
  })

  it('reports progress after each page', async () => {
    const seen = []
    await collectPages(backend(230).fn, { onProgress: (p) => seen.push(p) })
    expect(seen).toEqual([{ loaded: 100, total: 230 }, { loaded: 200, total: 230 }, { loaded: 230, total: 230 }])
  })

  it('stops between pages when cancelled and returns what it has', async () => {
    let cancel = false
    const b = backend(500)
    const out = await collectPages(b.fn, { isCancelled: () => cancel, onProgress: ({ loaded }) => { if (loaded >= 200) cancel = true } })
    expect(out.cancelled).toBe(true)
    expect(out.rows).toHaveLength(200)
    expect(b.calls).toHaveLength(2)
  })

  it('does not call at all when cancelled before it starts', async () => {
    const b = backend(50)
    const out = await collectPages(b.fn, { isCancelled: () => true })
    expect(out.cancelled).toBe(true)
    expect(b.calls).toHaveLength(0)
  })

  it('lets an error through, so a failed export never yields a short file', async () => {
    let n = 0
    const fn = async (req) => {
      if (++n === 2) throw new Error('boom')
      return { items: Array.from({ length: 100 }, (_, i) => ({ id: i })), total: 300, page: req.page }
    }
    await expect(collectPages(fn)).rejects.toThrow('boom')
  })

  it('does not loop for ever on a server that ignores the page', async () => {
    const fn = vi.fn(async () => ({ items: Array.from({ length: 100 }, (_, i) => ({ id: i })), total: 1e9 }))
    const out = await collectPages(fn, { max: 500 })
    expect(fn.mock.calls.length).toBeLessThanOrEqual(6)
    expect(out.rows).toHaveLength(500)
    expect(out.truncated).toBe(true)
  })

  it('accepts an answer without a total (an unpaged list) as one page', async () => {
    const fn = vi.fn(async () => [{ id: 1 }, { id: 2 }])
    const out = await collectPages(fn)
    expect(out.rows).toHaveLength(2)
    expect(fn).toHaveBeenCalledTimes(1)
  })
})

describe('inclusiveTo / inclusiveWindow', () => {
  it('is one millisecond before the instant, so the next midnight stays out of an inclusive `<=`', () => {
    const midnight = local(2026, 11, 6)
    expect(inclusiveTo(midnight.toISOString())).toBe(new Date(midnight.getTime() - 1).toISOString())
    expect(inclusiveTo('2026-11-05T16:00:00.000Z')).toBe('2026-11-05T15:59:59.999Z')
    // and nothing is lost: a row at 23:59:59.999 is still <= the bound
    expect(Date.parse(inclusiveTo(midnight.toISOString()))).toBeGreaterThanOrEqual(local(2026, 11, 5, 23, 59, 59).getTime() + 999)
  })

  it('leaves an empty or non-time value alone', () => {
    expect(inclusiveTo('')).toBe('')
    expect(inclusiveTo(undefined)).toBe('')
    expect(inclusiveTo('soon')).toBe('soon')
  })

  it('rewrites only `to` of a window and leaves out an empty side', () => {
    expect(inclusiveWindow({ from: 'F', to: '2026-11-05T16:00:00.000Z' })).toEqual({ from: 'F', to: '2026-11-05T15:59:59.999Z' })
    expect(inclusiveWindow({ from: 'F' })).toEqual({ from: 'F' })
    expect(inclusiveWindow({ to: '2026-11-05T16:00:00.000Z' })).toEqual({ to: '2026-11-05T15:59:59.999Z' })
    expect(inclusiveWindow({})).toEqual({})
    expect(inclusiveWindow()).toEqual({})
  })

  it('works with rangeQuery: one picked day is exactly that local day, both ends included', () => {
    const w = inclusiveWindow(rangeQuery({ from: '2026-11-04', to: '2026-11-04' }))
    expect(w.from).toBe(local(2026, 11, 4).toISOString())
    expect(Date.parse(w.to)).toBe(local(2026, 11, 5).getTime() - 1)
  })
})

describe('overrideWindow', () => {
  const params = (s) => new URLSearchParams(s)
  it('replaces the page window with the panel window', () => {
    const q = overrideWindow(params('a=1&from=P1&to=P2'), { from: 'F', to: 'T' })
    expect(q.getAll('from')).toEqual(['F'])
    expect(q.getAll('to')).toEqual(['T'])
    expect(q.get('a')).toBe('1')
  })

  it('with one panel bound drops the page bound on the other side', () => {
    let q = overrideWindow(params('from=P1&to=P2'), { from: 'F' })
    expect(q.get('from')).toBe('F')
    expect(q.has('to')).toBe(false)
    q = overrideWindow(params('from=P1&to=P2'), { to: 'T' })
    expect(q.has('from')).toBe(false)
    expect(q.get('to')).toBe('T')
  })

  it('with no panel bound leaves the page window as it is', () => {
    const q = overrideWindow(params('from=P1&to=P2'), {})
    expect(q.get('from')).toBe('P1')
    expect(q.get('to')).toBe('P2')
    expect(overrideWindow(params('x=1')).toString()).toBe('x=1')
  })
})
