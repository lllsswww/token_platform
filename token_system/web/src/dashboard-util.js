export function money(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return '—'
  return n.toFixed(4)
}

export function intFmt(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return '—'
  return Math.round(n).toLocaleString('zh-CN')
}

export function hello() {
  const h = new Date().getHours()
  if (h < 12) return '上午好'
  if (h < 18) return '下午好'
  return '晚上好'
}

export function clock(d = new Date()) {
  const pad = (n) => String(n).padStart(2, '0')
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

export function shortTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return String(iso)
  const pad = (n) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function dayKey(d) {
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

export function fillDays(items, valueOf, days = 7) {
  const buckets = []
  const now = new Date()
  for (let i = days - 1; i >= 0; i--) {
    const d = new Date(now.getFullYear(), now.getMonth(), now.getDate() - i)
    buckets.push({
      key: dayKey(d),
      label: `${d.getMonth() + 1}/${d.getDate()}`,
      value: 0,
    })
  }
  const index = new Map(buckets.map((b, i) => [b.key, i]))
  for (const item of items || []) {
    const t = new Date(item.created_at || 0)
    if (Number.isNaN(t.getTime())) continue
    const i = index.get(dayKey(t))
    if (i == null) continue
    buckets[i].value += Number(valueOf(item)) || 0
  }
  return buckets
}

export function topGroups(items, keyOf, valueOf, n = 5) {
  const map = new Map()
  for (const item of items || []) {
    const key = keyOf(item) || '未命名'
    map.set(key, (map.get(key) || 0) + (Number(valueOf(item)) || 0))
  }
  return [...map.entries()]
    .map(([label, value]) => ({ label, value }))
    .sort((a, b) => b.value - a.value)
    .slice(0, n)
}

export function usageQuery(days, pageSize = 100) {
  const to = new Date()
  const from = new Date(to.getTime() - days * 24 * 3600 * 1000)
  const q = new URLSearchParams()
  q.set('page', '1')
  q.set('page_size', String(pageSize))
  q.set('from', from.toISOString())
  q.set('to', to.toISOString())
  // Dashboard charts / KPIs only count billable successful calls.
  q.set('success_only', '1')
  return q.toString()
}

export function monthUsageQuery() {
  const to = new Date()
  const from = new Date(to.getFullYear(), to.getMonth(), 1)
  const q = new URLSearchParams()
  q.set('page', '1')
  q.set('page_size', '1')
  q.set('from', from.toISOString())
  q.set('to', to.toISOString())
  q.set('success_only', '1')
  return q.toString()
}

export function pickCurrentBill(items) {
  const now = Date.now()
  const dated = (items || []).map((b) => ({
    ...b,
    start: new Date(b.period_start || 0).getTime(),
    end: new Date(b.period_end || b.period_start || 0).getTime(),
  }))
  const hit = dated.find((b) => Number.isFinite(b.start) && Number.isFinite(b.end) && now >= b.start && now < b.end)
  if (hit) return hit
  dated.sort((a, b) => b.end - a.end)
  return dated[0] || null
}

export const payableStatuses = ['billed', 'overdue', 'issued']

export function receivableAmount(row) {
  const total = Number(row?.total_amount) || 0
  const credit = Number(row?.adjustment_total) || 0
  return Math.max(0, total - credit)
}

export function isReceivable(row) {
  if (!row || row.paid_at) return false
  if (String(row.billing_mode || 'prepaid').toLowerCase() !== 'postpay') return false
  if (!payableStatuses.includes(row.status)) return false
  return receivableAmount(row) > 0
}

export function payableBill(row) {
  return isReceivable(row)
}

export async function collectStatus(listFn, statuses, pageSize = 100) {
  const pages = await Promise.all(statuses.map((status) => listFn(`status=${encodeURIComponent(status)}&page_size=${pageSize}`)))
  const items = pages.flatMap((page) => page?.items || [])
  const total = pages.reduce((n, page) => n + Number(page?.total ?? (page?.items || []).length), 0)
  return { items, total, complete: total <= items.length }
}

export function channelBucket(item) {
  if (!item || item.status === 'disabled' || item.status === 'offline') return '停用'
  const h = item.health || {}
  if (h.breaker === 'open' || h.breaker === 'half') return '熔断'
  if (h.status === 'healthy') return '健康'
  if (h.status === 'unhealthy') return '不健康'
  return '未探活'
}

export const channelColors = {
  健康: '#1f7a5c',
  不健康: '#b42318',
  熔断: '#8a6d1a',
  未探活: '#5a8ca8',
  停用: '#8b939e',
}
