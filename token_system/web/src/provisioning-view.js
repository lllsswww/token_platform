// Pure helpers for the provisioning page (Provisioning.vue): labels, the
// request query, durations, the stats cards and the batch-retry limit. Kept
// free of Vue so they are unit tested directly.

export const PAGE_SIZE = 20
// A retry runs the whole Saga inside the request (and holds a DB lock), so the
// page never sends more than this many in one go and only two at a time.
export const MAX_BATCH_RETRY = 10
export const BATCH_RETRY_CONCURRENCY = 2

export const JOB_STATUSES = ['PENDING', 'PROVISIONING', 'ACTIVE', 'FAILED', 'ROLLED_BACK', 'PARTIAL']
export const IN_PROGRESS = ['PENDING', 'PROVISIONING']
export const PROBLEM = ['FAILED', 'ROLLED_BACK', 'PARTIAL']

const LABELS = { PENDING: '等待', PROVISIONING: '开通中', ACTIVE: '已开通', FAILED: '失败', ROLLED_BACK: '已回滚', PARTIAL: '部分回滚' }

export function jobLabel(status) {
  return LABELS[status] || status || ''
}

export function jobClass(status) {
  if (status === 'ACTIVE') return 'on'
  if (PROBLEM.includes(status)) return 'danger-badge'
  return 'warn'
}

export function isInProgress(status) {
  return IN_PROGRESS.includes(status)
}

export function isProblem(status) {
  return PROBLEM.includes(status)
}

// Only a platform session may retry (the route is platform-only) and only a
// job that ended badly.
export function canRetry(job) {
  return isProblem(job?.status)
}

const TYPE_LABELS = { token: 'Token', compute: 'GPU', storage: '存储', network: '网络' }

export function resourceTypeLabel(type) {
  return TYPE_LABELS[type] || type || ''
}

const INSTANCE_LABELS = { CREATING: '开通中', RUNNING: '运行中', RELEASED: '已释放', FAILED: '失败', COMPENSATE: '补偿中' }

export function instanceLabel(status) {
  return INSTANCE_LABELS[status] || status || ''
}

const STEP_LABELS = { running: '进行中', succeeded: '成功', failed: '失败' }
const COMPENSATE_LABELS = { succeeded: '已补偿', failed: '补偿失败' }

export function stepStatusLabel(status) {
  return STEP_LABELS[status] || status || ''
}

export function stepClass(status) {
  if (status === 'succeeded') return 'on'
  if (status === 'failed') return 'danger-badge'
  return 'warn'
}

export function compensateLabel(status) {
  return COMPENSATE_LABELS[status] || ''
}

// Elapsed time of one Saga step. A step that has started and not finished is
// still running, same wording as a job.
export function stepDuration(step) {
  return durationText({ started_at: step?.started_at, finished_at: step?.finished_at })
}

// "对象存储（存储）". The type is omitted when the name already is that word.
export function stepTitle(step) {
  const name = String(step?.name || '').trim()
  const type = resourceTypeLabel(step?.resource_type)
  if (name && type && name !== type) return `${name}（${type}）`
  return name || type || '步骤'
}

// plan_json is an array of plan items; anything else (null, an object, text)
// is treated as "no plan".
export function planItems(job) {
  const plan = job?.plan
  return Array.isArray(plan) ? plan : []
}

// "GPU 推理 ×2、对象存储 ×1": names from the plan, or from the instances when
// the plan is missing. Quantity 1 is left out to keep the cell short.
export function skuSummary(job, max = 3) {
  const parts = []
  const items = planItems(job)
  if (items.length) {
    for (const it of items) {
      const name = it.name || it.sku_code
      if (!name) continue
      const q = Number(it.quantity)
      parts.push(Number.isFinite(q) && q > 1 ? `${name} ×${q}` : name)
    }
  } else {
    for (const inst of job?.instances || []) {
      const name = inst.sku_name || inst.sku_code
      if (name) parts.push(name)
    }
  }
  if (!parts.length) return ''
  const shown = parts.slice(0, max).join('、')
  return parts.length > max ? `${shown} 等 ${parts.length} 项` : shown
}

function ms(iso) {
  if (!iso) return NaN
  return new Date(iso).getTime()
}

// Elapsed time of a job: started to finished, "进行中" while it has started but
// not finished, '' when it never started.
export function durationText(job) {
  const start = ms(job?.started_at)
  if (Number.isNaN(start)) return ''
  const end = ms(job?.finished_at)
  if (Number.isNaN(end)) return '进行中'
  return formatDuration(end - start)
}

export function formatDuration(totalMs) {
  if (!Number.isFinite(totalMs) || totalMs < 0) return ''
  if (totalMs < 1000) return '<1 秒'
  const s = Math.round(totalMs / 1000)
  if (s < 60) return `${s} 秒`
  const m = Math.floor(s / 60)
  if (m < 60) return `${m} 分 ${s % 60} 秒`
  const h = Math.floor(m / 60)
  return `${h} 时 ${m % 60} 分`
}

export function formatTime(iso) {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

export function formatFullTime(iso) {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

// A date input gives "2026-11-12". The server reads a bare date in its own
// time zone, but the user means *their* day, so the page sends RFC 3339
// instants: start of the chosen day, and for the upper bound the start of the
// day after (the server treats "to" as exclusive).
function localDayStart(dateStr, plusDays = 0) {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(dateStr || '')
  if (!m) return null
  const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]) + plusDays, 0, 0, 0, 0)
  return Number.isNaN(d.getTime()) ? null : d.toISOString()
}

// buildQuery turns the filter form into the query string of GET /provisioning.
// Empty values are left out so an untouched form sends only page and page_size.
export function buildQuery(filters, page, pageSize = PAGE_SIZE) {
  const q = new URLSearchParams()
  q.set('page', String(Math.max(1, page || 1)))
  q.set('page_size', String(pageSize))
  const statuses = (filters.statuses || []).filter((s) => JOB_STATUSES.includes(s))
  if (statuses.length) q.set('status', statuses.join(','))
  if (filters.tenant_id) q.set('tenant_id', String(filters.tenant_id))
  const text = (filters.q || '').trim()
  if (text) q.set('q', text)
  const from = localDayStart(filters.from)
  if (from) q.set('from', from)
  const to = localDayStart(filters.to, 1)
  if (to) q.set('to', to)
  return q.toString()
}

// Why a filter form cannot be sent, or '' when it can.
export function filterProblem(filters) {
  if (filters.from && filters.to && filters.to < filters.from) return '结束日期不能早于开始日期'
  return ''
}

// The three cards come from GET /provisioning/stats, never from the rows on
// screen: running = PENDING + PROVISIONING, failed = FAILED + ROLLED_BACK +
// PARTIAL.
export function statsCards(stats) {
  const by = stats?.by_status || {}
  const sum = (list) => list.reduce((n, s) => n + Number(by[s] || 0), 0)
  return { running: sum(IN_PROGRESS), active: Number(by.ACTIVE || 0), failed: sum(PROBLEM), total: Number(stats?.total || 0) }
}

export function pageCount(total, pageSize = PAGE_SIZE) {
  return Math.max(1, Math.ceil(Number(total || 0) / pageSize))
}

// Polling is only worth it while something can still change by itself.
export function needsPolling(stats, items) {
  if (statsCards(stats).running > 0) return true
  return (items || []).some((j) => isInProgress(j.status))
}

// Runs fn over list with at most `limit` in flight. Every item is attempted
// even when an earlier one failed; results keep the input order.
export async function runLimited(list, limit, fn) {
  const results = new Array(list.length)
  let next = 0
  async function worker() {
    while (next < list.length) {
      const i = next++
      try {
        results[i] = { ok: true, value: await fn(list[i], i) }
      } catch (error) {
        results[i] = { ok: false, error }
      }
    }
  }
  const n = Math.max(1, Math.min(limit, list.length))
  await Promise.all(Array.from({ length: n }, worker))
  return results
}
