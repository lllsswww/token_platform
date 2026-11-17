// Pure helpers for the platform's resource overview (ResourceOverview.vue) and
// the force-release dialog (ForceReleaseDialog.vue): which rows offer the
// buttons, the list query, the impact lines and the form checks. No Vue here,
// so they are unit tested directly.

export const FORCE_REASON_MIN = 10
export const FORCE_TICKET_MAX = 64
export const OVERVIEW_PAGE_SIZE = 20

// The path of the force-release routes. kind is 'job' (a provisioning id) or
// 'instance' (an instance id); either way the whole job is released.
export function forceReleasePath(kind, id) {
  const base = kind === 'instance' ? 'resources' : 'provisioning'
  return `/api/v1/${base}/${encodeURIComponent(id)}/force-release`
}

// Instances that are stuck, as opposed to running, being created or released.
export const ABNORMAL_INSTANCE = ['FAILED', 'COMPENSATE']

export const INSTANCE_STATUSES = ['CREATING', 'RUNNING', 'FAILED', 'COMPENSATE', 'RELEASED']

const INSTANCE_LABELS = { CREATING: '开通中', RUNNING: '运行中', FAILED: '失败', COMPENSATE: '补偿中', RELEASED: '已释放' }

export function instanceStatusLabel(status) {
  return INSTANCE_LABELS[status] || status || ''
}

export function instanceStatusClass(status) {
  if (status === 'RUNNING') return 'on'
  if (ABNORMAL_INSTANCE.includes(status)) return 'danger-badge'
  return 'warn'
}

export function isAbnormalInstance(inst) {
  return ABNORMAL_INSTANCE.includes(inst?.status)
}

// A row gets "重试" and "强制释放" when the instance is stuck. The server has the
// last word (the impact summary says whether the job may be force-released).
export function canOfferRetry(inst) {
  return isAbnormalInstance(inst) && !!inst?.provisioning_id
}

export function canOfferForceRelease(inst) {
  return isAbnormalInstance(inst)
}

// A job-level offer for the provisioning page: failed, rolled back with
// leftovers, or partly rolled back. Active and in-flight jobs never offer it.
export function canOfferJobForceRelease(job) {
  if (!job) return false
  if (job.status === 'FAILED' || job.status === 'PARTIAL') return true
  if (job.status === 'ROLLED_BACK') return (job.instances || []).some((i) => i.status && i.status !== 'RELEASED')
  return false
}

// Status presets of the overview; the server takes the statuses comma-separated.
export const STATUS_GROUPS = [
  { key: 'abnormal', label: '异常（失败 / 补偿中）', statuses: ['FAILED', 'COMPENSATE'] },
  { key: 'running', label: '运行中', statuses: ['RUNNING'] },
  { key: 'creating', label: '开通中', statuses: ['CREATING'] },
  { key: 'released', label: '已释放', statuses: ['RELEASED'] },
  { key: 'all', label: '全部', statuses: [] },
]

export const RESOURCE_TYPES = [
  { key: 'compute', label: 'GPU' },
  { key: 'storage', label: '存储' },
  { key: 'network', label: '网络' },
  { key: 'token', label: 'Token' },
]

export function statusGroupStatuses(key) {
  return STATUS_GROUPS.find((g) => g.key === key)?.statuses || []
}

export function emptyOverviewFilters() {
  return { group: 'abnormal', resource_type: '', tenant_id: '', sku_code: '', cluster: '', q: '' }
}

// The query string of GET /resources for the overview filters. Empty values are
// left out.
export function buildOverviewQuery(filters, page = 1, pageSize = OVERVIEW_PAGE_SIZE) {
  const q = new URLSearchParams()
  q.set('page', String(Math.max(1, page || 1)))
  q.set('page_size', String(pageSize))
  const statuses = statusGroupStatuses(filters.group)
  if (statuses.length) q.set('status', statuses.join(','))
  if (filters.resource_type) q.set('resource_type', filters.resource_type)
  if (filters.tenant_id) q.set('tenant_id', String(filters.tenant_id))
  for (const key of ['sku_code', 'cluster', 'q']) {
    const text = String(filters[key] || '').trim()
    if (text) q.set(key, text)
  }
  return q.toString()
}

export function isOverviewFiltered(filters) {
  const f = filters || {}
  return !!(f.group !== 'abnormal' || f.resource_type || f.tenant_id || String(f.sku_code || '').trim() || String(f.cluster || '').trim() || String(f.q || '').trim())
}

// What the impact summary says in words. plan is the answer of
// GET .../force-release.
export function impactLines(plan) {
  const t = plan?.totals || {}
  const lines = []
  const done = t.already_released ? `（已释放的 ${t.already_released} 个不再处理）` : ''
  lines.push(`释放该开通任务里尚未释放的 ${t.to_release || 0} 个实例${done}。`)
  const parts = []
  if (t.gpu_count) parts.push(`${t.gpu_count} 张 GPU 卡退回计算池`)
  if (t.capacity_gb) parts.push(`${t.capacity_gb} GB 存储容量`)
  if (t.bandwidth_mbps) parts.push(`${t.bandwidth_mbps} Mbps 带宽`)
  if (parts.length) lines.push(`将归还：${parts.join('，')}。`)
  if (t.holds) lines.push(`清除 ${t.holds} 条库存占用记录。`)
  lines.push('任务会进入「已回滚」，之后不能再重试。')
  return lines
}

export function reasonLength(text) {
  return Array.from(String(text ?? '').trim()).length
}

// Why the force-release form cannot be sent, or '' when it can. expected is the
// id the operator must type.
export function forceFormProblem({ reason, ticket, confirm, expected }) {
  if (reasonLength(reason) < FORCE_REASON_MIN) return `请填写强制释放的原因（至少 ${FORCE_REASON_MIN} 个字）`
  if (Array.from(String(ticket ?? '').trim()).length > FORCE_TICKET_MAX) return `工单号不能超过 ${FORCE_TICKET_MAX} 个字符`
  if (String(confirm ?? '').trim() !== String(expected ?? '').trim() || !String(expected ?? '').trim()) return `请输入 ${expected} 以确认`
  return ''
}

// The body of POST .../force-release.
export function forceBody({ reason, ticket, confirm }) {
  const body = { confirm: String(confirm ?? '').trim(), reason: String(reason ?? '').trim() }
  const t = String(ticket ?? '').trim()
  if (t) body.ticket_no = t
  return body
}
