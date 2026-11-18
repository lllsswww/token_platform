// Pure helpers behind the alert page and the dashboard's "运行与待办" panel.
// The thresholds live on the server (KAFKA_LAG_ALERT, CAPACITY_ALERT_PCT, ...):
// nothing here decides whether something is an alert, it only presents what
// GET /api/v1/alerts returned.

const SEVERITY_LABEL = { red: '红', yellow: '黄' }

// Where an alert came from. "controlplane" is the platform's own dependencies
// (MySQL, Redis, Kafka, breakers, reconciliation); "resource" is the resource
// rules (provisioning, GPU pools, inventory, prices, compute, KYC).
const SOURCE_LABEL = {
  controlplane: '平台依赖',
  resource: '资源',
  gateway: '网关',
  commerce: '计费',
}

export function severityLabel(severity) {
  return SEVERITY_LABEL[severity] || severity || ''
}

export function sourceLabel(source) {
  const key = source || 'controlplane'
  return Object.hasOwn(SOURCE_LABEL, key) ? SOURCE_LABEL[key] : key
}

// Tone class shared with the dashboard's todo list and badges.
export function severityTone(severity) {
  if (severity === 'red') return 'tone-danger'
  if (severity === 'yellow') return 'tone-warn'
  return ''
}

// The sources present in items, as select options (stable order: known first).
export function alertSources(items) {
  const seen = new Set()
  for (const a of items || []) seen.add(a.source || 'controlplane')
  const known = Object.keys(SOURCE_LABEL).filter((s) => seen.has(s))
  const other = [...seen].filter((s) => !Object.hasOwn(SOURCE_LABEL, s)).sort()
  return [...known, ...other].map((value) => ({ value, label: sourceLabel(value) }))
}

// filter.severity / filter.source: '' means all.
export function filterAlerts(items, filter = {}) {
  const { severity = '', source = '' } = filter
  return (items || []).filter((a) => {
    if (severity && a.severity !== severity) return false
    if (source && (a.source || 'controlplane') !== source) return false
    return true
  })
}

export function countBySeverity(items) {
  const out = { red: 0, yellow: 0 }
  for (const a of items || []) {
    if (a.severity in out) out[a.severity] += 1
  }
  return out
}

// Whether the signed-in user may open the page a link points at. A link the
// router does not know, or one the user lacks the capability for, must be shown
// as plain text: following it would only land on a "no permission" page.
export function linkAllowed(router, link, hasCap) {
  // "//host" is a protocol-relative URL, not a route
  if (!link || typeof link !== 'string' || !link.startsWith('/') || link.startsWith('//')) return false
  let resolved
  try {
    resolved = router.resolve(link)
  } catch {
    return false
  }
  if (!resolved.matched || resolved.matched.length === 0) return false
  const caps = resolved.meta?.caps
  if (!Array.isArray(caps) || caps.length === 0) return true
  return caps.some((c) => hasCap(c))
}

// Dashboard rows for the server's todos: { text, to, tone }. `to` is null when
// the user cannot open the target.
export function todoRows(todos, router, hasCap) {
  return (todos || []).map((t) => ({
    key: t.id || t.text,
    text: t.text,
    to: linkAllowed(router, t.link, hasCap) ? t.link : null,
    tone: severityTone(t.severity),
  }))
}

// Consecutive sightings of the current episode. Missing or zero means the
// server has not recorded this alert yet (an older process, or the first paint
// before an evaluation).
export function episodeCount(alert) {
  const n = Number(alert?.count)
  return Number.isInteger(n) && n > 0 ? n : 0
}

// silenceActive is true while silence_until is still in the future.
// `now` is a millisecond timestamp, so tests can pin the clock.
export function silenceActive(alert, now = Date.now()) {
  if (!alert?.silence_until) return false
  const until = new Date(alert.silence_until).getTime()
  return !Number.isNaN(until) && until > now
}

export function formatSince(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

// Meter colour for a share of GPU cards in use, relative to the alert limit the
// server reports (CAPACITY_ALERT_PCT). Falls back to 90 when the server is old.
export function capacityTone(pct, limit) {
  const l = Number(limit) > 0 ? Number(limit) : 90
  if (pct >= l) return 'danger'
  if (pct >= l - 10) return 'warn'
  return ''
}
