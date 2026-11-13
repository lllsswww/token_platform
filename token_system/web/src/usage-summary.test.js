import { describe, expect, it } from 'vitest'
import {
  USAGE_RANGES, rangeInfo, usageWindow, usageSummaryQuery, seriesFromBuckets, barsFromGroups, usageNote,
} from './usage-summary'

// Local-time dates throughout: the helpers align to the viewer's calendar, so
// the expectations are built the same way and hold in any time zone.
const now = new Date(2026, 10, 13, 15, 42, 7) // 2026-11-13 15:42:07 local

describe('usageWindow', () => {
  it('24h starts at the top of the hour 23 hours back', () => {
    const w = usageWindow('24h', now)
    expect(w.from).toEqual(new Date(2026, 10, 12, 16, 0, 0))
    expect(w.to.getTime()).toBe(now.getTime())
  })

  it('7d and 30d start at local midnight, counting today as the last day', () => {
    expect(usageWindow('7d', now).from).toEqual(new Date(2026, 10, 7, 0, 0, 0))
    expect(usageWindow('30d', now).from).toEqual(new Date(2026, 9, 15, 0, 0, 0))
  })

  it('reports the offset east of UTC in minutes', () => {
    expect(usageWindow('7d', now).tz).toBe(-now.getTimezoneOffset())
  })

  it('crosses a month boundary correctly', () => {
    const first = new Date(2026, 11, 2, 9, 0, 0)
    expect(usageWindow('7d', first).from).toEqual(new Date(2026, 10, 26, 0, 0, 0))
    expect(usageWindow('24h', new Date(2026, 11, 1, 5, 30)).from).toEqual(new Date(2026, 10, 30, 6, 0, 0))
  })

  it('falls back to the default range for an unknown id', () => {
    expect(rangeInfo('nope').id).toBe('7d')
    expect(USAGE_RANGES.map((r) => r.id)).toEqual(['24h', '7d', '30d'])
  })
})

describe('usageSummaryQuery', () => {
  it('asks for the range\'s own bucket by default', () => {
    expect(new URLSearchParams(usageSummaryQuery('24h', undefined, { now })).get('group')).toBe('hour')
    expect(new URLSearchParams(usageSummaryQuery('7d', undefined, { now })).get('group')).toBe('day')
  })

  it('sends the window as RFC 3339 instants, the offset, and the limit for rankings', () => {
    const q = new URLSearchParams(usageSummaryQuery('7d', 'model', { now, limit: 5 }))
    expect(q.get('group')).toBe('model')
    expect(q.get('from')).toBe(new Date(2026, 10, 7).toISOString())
    expect(q.get('to')).toBe(now.toISOString())
    expect(q.get('tz_offset')).toBe(String(-now.getTimezoneOffset()))
    expect(q.get('limit')).toBe('5')
  })

  it('omits limit when none is given', () => {
    expect(new URLSearchParams(usageSummaryQuery('7d', 'day', { now })).has('limit')).toBe(false)
  })

  it('never asks for more than the server allows', () => {
    // server: hour <= 8 days, day <= 93 days
    const hour = usageWindow('24h', now)
    expect(hour.to - hour.from).toBeLessThanOrEqual(24 * 3600 * 1000)
    const day = usageWindow('30d', now)
    expect(day.to - day.from).toBeLessThanOrEqual(31 * 24 * 3600 * 1000)
  })
})

describe('seriesFromBuckets', () => {
  const items = [
    { key: '2026-11-12', label: '11/12', requests: 7, total_tokens: 70 },
    { key: '2026-11-13', label: '11/13', requests: 0, total_tokens: 0 },
  ]

  it('plots the chosen metric and keeps empty buckets', () => {
    expect(seriesFromBuckets(items, 'requests')).toEqual([
      { key: '2026-11-12', label: '11/12', value: 7 },
      { key: '2026-11-13', label: '11/13', value: 0 },
    ])
    expect(seriesFromBuckets(items, 'total_tokens').map((p) => p.value)).toEqual([70, 0])
  })

  it('copes with a missing list and non-numeric values', () => {
    expect(seriesFromBuckets(undefined)).toEqual([])
    expect(seriesFromBuckets([{ key: 'k', requests: 'x' }])[0]).toEqual({ key: 'k', label: 'k', value: 0 })
  })
})

describe('barsFromGroups', () => {
  it('lists the ranking and appends the remainder as the last row', () => {
    const data = {
      items: [{ key: 'a', label: 'a', total_tokens: 500 }, { key: 'b', label: 'b', total_tokens: 300 }],
      others: { label: '其他', total_tokens: 200 },
    }
    expect(barsFromGroups(data)).toEqual([
      { label: 'a', value: 500 }, { label: 'b', value: 300 }, { label: '其他', value: 200 },
    ])
  })

  it('adds nothing when the remainder is zero or absent', () => {
    expect(barsFromGroups({ items: [{ label: 'a', total_tokens: 1 }] })).toHaveLength(1)
    expect(barsFromGroups({ items: [], others: { label: '其他', total_tokens: 0 } })).toEqual([])
    expect(barsFromGroups(null)).toEqual([])
  })

  it('takes labels from the caller when asked', () => {
    const rows = barsFromGroups({ items: [{ key: 'gpt', total_tokens: 5 }] }, 'total_tokens', (it) => it.label || it.key || '未知模型')
    expect(rows[0].label).toBe('gpt')
  })
})

describe('usageNote', () => {
  it('says how many requests the whole range holds', () => {
    expect(usageNote({ requests: 12345 }, '7d')).toContain('12,345')
    expect(usageNote({ requests: 12345 }, '7d')).toContain('近 7 日')
    expect(usageNote({ requests: 12345 }, '24h')).toContain('近 24 小时')
  })

  it('says so when there is nothing', () => {
    expect(usageNote({ requests: 0 }, '30d')).toContain('还没有成功请求')
    expect(usageNote(undefined, '7d')).toContain('还没有成功请求')
  })
})
