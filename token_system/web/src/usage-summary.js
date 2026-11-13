// Helpers for the dashboards' use of GET /usage/summary (batch 4B).
//
// The server aggregates in SQL; the browser only chooses the window and draws
// the buckets it gets back. Nothing here counts requests.

export const USAGE_RANGES = [
  { id: '24h', label: '24 小时', title: '近 24 小时', group: 'hour' },
  { id: '7d', label: '7 天', title: '近 7 日', group: 'day', days: 7 },
  { id: '30d', label: '30 天', title: '近 30 日', group: 'day', days: 30 },
]

export const DEFAULT_USAGE_RANGE = '7d'

export function rangeInfo(id) {
  return USAGE_RANGES.find((r) => r.id === id) || USAGE_RANGES.find((r) => r.id === DEFAULT_USAGE_RANGE)
}

// usageWindow returns the [from, to] the chart covers, aligned to the viewer's
// calendar: 24h is the current hour and the 23 before it; 7d and 30d are today
// and the days before it, from local midnight. `tz` is minutes east of UTC.
export function usageWindow(id, now = new Date()) {
  const info = rangeInfo(id)
  const to = new Date(now.getTime())
  let from
  if (info.group === 'hour') {
    from = new Date(now.getFullYear(), now.getMonth(), now.getDate(), now.getHours() - 23)
  } else {
    from = new Date(now.getFullYear(), now.getMonth(), now.getDate() - (info.days - 1))
  }
  return { from, to, tz: -now.getTimezoneOffset() }
}

// usageSummaryQuery builds the query string for one panel. `group` overrides
// the range's own bucket (day or hour) for the model and tenant rankings.
export function usageSummaryQuery(id, group, { now = new Date(), limit } = {}) {
  const info = rangeInfo(id)
  const w = usageWindow(id, now)
  const q = new URLSearchParams()
  q.set('group', group || info.group)
  q.set('from', w.from.toISOString())
  q.set('to', w.to.toISOString())
  q.set('tz_offset', String(w.tz))
  if (limit) q.set('limit', String(limit))
  return q.toString()
}

// seriesFromBuckets turns the server's day or hour buckets into chart bars.
// `metric` is the field to plot (requests or total_tokens).
export function seriesFromBuckets(items, metric = 'requests') {
  return (items || []).map((it) => ({ key: it.key, label: it.label || it.key, value: Number(it[metric]) || 0 }))
}

// barsFromGroups turns a model or tenant ranking into list rows, with the
// remainder of the window as a last row when the top rows leave some out.
export function barsFromGroups(data, metric = 'total_tokens', labelOf = (it) => it.label || it.key) {
  const rows = (data?.items || []).map((it) => ({ label: labelOf(it), value: Number(it[metric]) || 0 }))
  const rest = data?.others
  if (rest && Number(rest[metric]) > 0) rows.push({ label: rest.label || '其他', value: Number(rest[metric]) })
  return rows
}

// usageNote is the sentence under the chart.
export function usageNote(totals, id) {
  const title = rangeInfo(id).title
  const n = Number(totals?.requests) || 0
  if (!n) return `${title}还没有成功请求。`
  return `${title}共 ${n.toLocaleString('zh-CN')} 次成功请求，来自库内汇总，不是明细抽样。`
}
