// Pure helpers of the compute pools page (batch 4C): what to offer in the
// cluster / model boxes, whether a model matches what the cluster reports, how
// healthy the reported GPUs are, which SKUs use a pool, and what a save changes.

const clean = (v) => String(v ?? '').trim()
const same = (a, b) => clean(a).toLowerCase() === clean(b).toLowerCase()

function groupsOf(summary) {
  return Array.isArray(summary?.gpu?.groups) ? summary.gpu.groups : []
}

function uniq(values) {
  const seen = new Map()
  for (const v of values) {
    const t = clean(v)
    if (t && !seen.has(t.toLowerCase())) seen.set(t.toLowerCase(), t)
  }
  return [...seen.values()].sort((a, b) => a.localeCompare(b))
}

// Clusters worth offering: the ones that report GPUs plus the ones a pool
// already uses. Typing anything else stays possible (the box is a combo box).
export function clusterOptions(summary, pools) {
  return uniq([...groupsOf(summary).map((g) => g.cluster_ref), ...(pools || []).map((p) => p.cluster_ref)])
}

// Models worth offering for a cluster: what that cluster reports; with no
// cluster chosen (or one that reports nothing), every reported model.
export function modelOptions(summary, pools, cluster) {
  const groups = groupsOf(summary)
  const mine = cluster ? groups.filter((g) => same(g.cluster_ref, cluster)) : []
  const source = mine.length ? mine : groups
  const fromPools = (pools || []).filter((p) => !cluster || same(p.cluster_ref, cluster)).map((p) => p.gpu_type)
  return uniq([...source.map((g) => g.model), ...fromPools])
}

// modelCheck: the yellow hint under the form. reconcilePools matches the model
// of a pool with the reported one without regard to case, so this does too.
//   level 'none'  nothing to say (no data to compare with, or fields empty)
//   level 'ok'    the cluster reports this model
//   level 'warn'  it does not
// `summary` is null when the report could not be read: then there is no
// opinion, rather than a false alarm.
export function modelCheck({ cluster, model }, summary) {
  const c = clean(cluster)
  const m = clean(model)
  if (!summary || !c || !m) return { level: 'none', message: '' }
  const groups = groupsOf(summary).filter((g) => same(g.cluster_ref, c))
  if (!groups.length) {
    return {
      level: 'warn',
      message: `集群「${c}」目前没有 GPU 上报。容量只能手工填写，等上报到达后才会自动更新。`,
    }
  }
  const models = uniq(groups.map((g) => g.model))
  if (models.some((x) => same(x, m))) return { level: 'ok', message: '' }
  return {
    level: 'warn',
    message: `集群「${c}」的上报里没有型号「${m}」（已上报：${models.join('、')}）。型号对不上时，这个池的容量不会随上报更新。`,
  }
}

// gpuHealth: the "GPU 设备健康" card, from the inventory summary.
//   state none  no GPU report at all
//         bad   at least one unhealthy card
//         warn  a report is stale, or cards are draining
//         ok    everything reported is healthy and fresh
export function gpuHealth(summary) {
  const groups = groupsOf(summary)
  const out = { state: 'none', total: 0, idle: 0, allocated: 0, unhealthy: 0, draining: 0, staleNodes: 0, ageSec: -1 }
  if (!groups.length) return out
  for (const g of groups) {
    out.total += g.total || 0
    out.idle += g.idle || 0
    out.allocated += g.allocated || 0
    out.unhealthy += g.unhealthy || 0
    out.draining += g.draining || 0
    if (g.fresh === false) out.staleNodes += 1
    if (typeof g.age_sec === 'number' && g.age_sec >= 0 && (out.ageSec < 0 || g.age_sec < out.ageSec)) out.ageSec = g.age_sec
  }
  if (out.unhealthy > 0) out.state = 'bad'
  else if (out.staleNodes > 0 || out.draining > 0) out.state = 'warn'
  else out.state = 'ok'
  return out
}

// refCounts: for every compute pool id, how many SKUs point at it. Token SKUs
// and SKUs of another type never do. `onSale` counts the ones on the shelf.
export function refCounts(skus) {
  const map = new Map()
  for (const sku of skus || []) {
    if (sku?.resource_type !== 'compute') continue
    const id = Number(sku.spec?.pool_id)
    if (!Number.isInteger(id) || id <= 0) continue
    const row = map.get(id) || { total: 0, onSale: 0 }
    row.total += 1
    if (sku.status === 'on_sale') row.onSale += 1
    map.set(id, row)
  }
  return map
}

export const STATUS_LABEL = { active: '可用', maintenance: '维护' }

// poolChanges: what saving would change, as lines for the confirm box. Fields
// that did not change are left out; an empty result means "nothing to save".
export function poolChanges(before, after) {
  const rows = []
  const add = (label, from, to) => {
    if (String(from) !== String(to)) rows.push({ label, from, to })
  }
  add('名称', clean(before.name), clean(after.name))
  add('集群引用', clean(before.cluster_ref), clean(after.cluster_ref))
  add('GPU 型号', clean(before.gpu_type), clean(after.gpu_type))
  add('卡数容量', Number(before.capacity) || 0, Number(after.capacity) || 0)
  add('闲置回收 TTL', Number(before.idle_ttl_sec) || 0, Math.max(0, Number(after.idle_ttl_sec) || 0))
  add('状态', STATUS_LABEL[before.status] || before.status, STATUS_LABEL[after.status] || after.status)
  return rows
}

// poolImpact: what the operator should know before confirming.
export function poolImpact(before, after, changes) {
  const lines = changes.map((c) => `${c.label}：${c.from === '' ? '（空）' : c.from} → ${c.to === '' ? '（空）' : c.to}`)
  const cap = Number(after.capacity) || 0
  if (changes.some((c) => c.label === '卡数容量') && cap < (Number(before.used) || 0)) {
    lines.push(`新容量 ${cap} 低于已占用的 ${before.used} 张：已有实例不受影响，但不会再分配新卡。`)
  }
  if (before.status === 'active' && after.status === 'maintenance') {
    lines.push('维护中的池不会再被分配 GPU；已经运行的实例不受影响。')
  }
  if (changes.some((c) => c.label === '集群引用' || c.label === 'GPU 型号')) {
    lines.push('集群或型号变了：引用这个池的商品会按新的集群和型号交付，容量也按新的上报对账。')
  }
  return lines
}
