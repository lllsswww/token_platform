// CSV export by date range (follow-up to batch 3B / P1). The export panel lets
// the operator pick a start and an end DATE; this file turns those dates into
// the window the server filters on and walks the paged list endpoints to collect
// every row in it, instead of exporting only the page on screen.
//
// The window is half open, [from, to), in the browser's local time:
//   from = 00:00 of the start date,  to = 00:00 of the day AFTER the end date
// so picking the same date twice means exactly that one local day. Both are sent
// as RFC 3339 instants, which every list endpoint that takes a window reads the
// same way regardless of the server's own time zone.

import { normalizePage } from './paged-list'

// One export never reads more than this many rows. A browser holding a few
// hundred thousand rows as JSON and then as one CSV string is where this stops
// being a console feature, so a larger window is cut off and said so.
export const MAX_EXPORT_ROWS = 10000
export const EXPORT_PAGE_SIZE = 100

const DATE_RE = /^(\d{4})-(\d{2})-(\d{2})$/

function pad(n) {
  return String(n).padStart(2, '0')
}

// 'YYYY-MM-DD' of a Date in local time (what <input type="date"> uses).
export function dateString(d) {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

// 'YYYY-MM-DD HH:mm:ss' of an RFC 3339 instant in local time, for a CSV cell
// (Excel reads this as a date-time; the raw 2026-11-13T01:30:00Z is not). A
// value that is not a time is returned as it is, an empty one as ''.
export function dateTimeText(value) {
  if (value === undefined || value === null || value === '') return ''
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return String(value)
  return `${dateString(d)} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

// RFC 3339 instant of local midnight of a date string, plus whole days; '' when
// the string is not a real date (2026-02-31 is rejected, not rolled over).
export function dayStartISO(dateStr, plusDays = 0) {
  const m = DATE_RE.exec(dateStr || '')
  if (!m) return ''
  const y = Number(m[1])
  const mo = Number(m[2])
  const d = Number(m[3])
  const check = new Date(y, mo - 1, d)
  if (check.getFullYear() !== y || check.getMonth() !== mo - 1 || check.getDate() !== d) return ''
  const out = new Date(y, mo - 1, d + plusDays, 0, 0, 0, 0)
  return Number.isNaN(out.getTime()) ? '' : out.toISOString()
}

// Why a pair of dates cannot be exported, or '' when it can. Either side may be
// empty (an open end).
export function rangeProblem({ from = '', to = '' } = {}) {
  if (from && !dayStartISO(from)) return '开始日期不正确'
  if (to && !dayStartISO(to)) return '结束日期不正确'
  if (from && to && to < from) return '结束日期不能早于开始日期'
  return ''
}

// The query values for a pair of dates; an empty side is left out.
export function rangeQuery({ from = '', to = '' } = {}) {
  const out = {}
  const f = dayStartISO(from)
  const t = dayStartISO(to, 1)
  if (f) out.from = f
  if (t) out.to = t
  return out
}

// Some list endpoints (customer usage, ledger, orders, recharges) read `to` as
// INCLUSIVE ("created_at <= to") instead of half open. Their created_at columns
// are DATETIME(3), so "up to but not including T" is T minus one millisecond;
// without it a row stamped exactly at the next midnight lands in the previous
// day's file. A value that is not a time is returned as it is, an empty one as ''.
export function inclusiveTo(iso) {
  if (!iso) return ''
  const t = Date.parse(iso)
  return Number.isNaN(t) ? iso : new Date(t - 1).toISOString()
}

// The window `collectPages` hands to fetchPage, rewritten for such an endpoint.
export function inclusiveWindow({ from, to } = {}) {
  const out = {}
  if (from) out.from = from
  if (to) out.to = inclusiveTo(to)
  return out
}

// Puts the export panel's window on a query. When the panel has a date the
// window REPLACES the page's own from / to filter (a page filter that would cut
// the chosen days short must not apply); with no date at all the page's filter
// stays. `params` is a URLSearchParams and is changed in place.
export function overrideWindow(params, { from, to } = {}) {
  if (from || to) {
    params.delete('from')
    params.delete('to')
    if (from) params.set('from', from)
    if (to) params.set('to', to)
  }
  return params
}

export function hasRange(range) {
  return !!(range && (range.from || range.to))
}

// Quick picks. 'today' is today only; '7d' and '30d' end today and include it.
export function presetRange(key, now = new Date()) {
  const today = dateString(now)
  const back = (days) => dateString(new Date(now.getFullYear(), now.getMonth(), now.getDate() - days))
  switch (key) {
    case 'today': return { from: today, to: today }
    case '7d': return { from: back(6), to: today }
    case '30d': return { from: back(29), to: today }
    case 'month': return { from: dateString(new Date(now.getFullYear(), now.getMonth(), 1)), to: today }
    default: return { from: '', to: '' }
  }
}

// A short, file-name safe text for the chosen window: '2026-11-01至2026-11-15',
// '2026-11-01起' (from only), '2026-11-15止' (to only), '' (none). It is kept
// apart from the timestamp the file name ends with (…-20261116-1112.csv).
export function rangeFileTag({ from = '', to = '' } = {}) {
  const f = DATE_RE.test(from) ? from : ''
  const t = DATE_RE.test(to) ? to : ''
  if (!f && !t) return ''
  if (!t) return `${f}起`
  if (!f) return `${t}止`
  return `${f}至${t}`
}

export function exportBaseName(base, range) {
  const tag = rangeFileTag(range)
  return tag ? `${base}_${tag}` : base
}

// collectPages walks fetchPage over the window until every row is read.
//
//   fetchPage({ page, pageSize, from, to }) -> { items, total }
//
// It stops at `total`, at an empty page, or at `max` rows (then `truncated` is
// true and `total` still says how many there are). `isCancelled()` is checked
// between pages; a cancelled run returns what it has with `cancelled: true`.
// An error from fetchPage is not caught: the export fails as a whole, never
// with a silently short file.
export async function collectPages(fetchPage, {
  range = {},
  pageSize = EXPORT_PAGE_SIZE,
  max = MAX_EXPORT_ROWS,
  isCancelled = () => false,
  onProgress = () => {},
} = {}) {
  const win = rangeQuery(range)
  const rows = []
  let total = 0
  // a server that ignores `page` would hand back the same rows for ever
  const maxPages = Math.ceil(max / pageSize) + 1
  for (let page = 1; page <= maxPages; page++) {
    if (isCancelled()) return { rows, total, truncated: false, cancelled: true }
    const data = await fetchPage({ page, pageSize, ...win })
    const got = normalizePage(data, { pageSize })
    total = got.total
    if (!got.items.length) break
    rows.push(...got.items)
    onProgress({ loaded: Math.min(rows.length, max), total: Math.max(total, rows.length) })
    if (rows.length >= total || rows.length >= max) break
  }
  const truncated = rows.length > max || total > max
  return { rows: rows.length > max ? rows.slice(0, max) : rows, total, truncated, cancelled: false }
}
