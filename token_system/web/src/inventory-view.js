// Pure helpers behind the "资源库存" page: how reported inventory is shown, and
// how a manual report is built and checked before it is sent.
import { FormError } from './form-error'

const nf = new Intl.NumberFormat('en-US')

export function num(n) {
  return nf.format(Number.isFinite(Number(n)) ? Number(n) : 0)
}

export function gbText(gb) {
  return `${num(gb)} GB`
}

export function mbpsText(mbps) {
  return `${num(mbps)} Mbps`
}

// ageText: how long ago an observation was made. age_sec < 0 = never observed.
export function ageText(sec) {
  if (sec === undefined || sec === null || sec < 0) return '从未上报'
  if (sec < 5) return '刚刚'
  if (sec < 60) return `${sec} 秒前`
  if (sec < 3600) return `${Math.floor(sec / 60)} 分钟前`
  if (sec < 86400) return `${Math.floor(sec / 3600)} 小时前`
  return `${Math.floor(sec / 86400)} 天前`
}

// States the server reports (inventory.State*). Anything but "ok" takes no
// part in allocation. "stale" is not "sold out": the amount is unknown.
const STATES = {
  ok: { label: '正常', tone: 'on' },
  stale: { label: '已过期，不参与分配', tone: 'danger-badge' },
  unreachable: { label: '不可达，不参与分配', tone: 'danger-badge' },
  unhealthy: { label: '不健康，不参与分配', tone: 'danger-badge' },
  detached: { label: '网络未接入，不参与分配', tone: 'warn' },
}

export function stateInfo(state) {
  return STATES[state] || { label: state || '未知', tone: 'warn' }
}

// GPU rows have no `state`; they are either fresh or stale.
export function gpuState(group) {
  return group.fresh ? STATES.ok : STATES.stale
}

export function staleCount(rows) {
  return (rows || []).filter((r) => r.fresh === false).length
}

// groupGPUByCluster folds the per-node groups into one block per cluster.
export function groupGPUByCluster(groups) {
  const map = new Map()
  for (const g of groups || []) {
    let c = map.get(g.cluster_ref)
    if (!c) {
      c = { cluster_ref: g.cluster_ref, nodes: [], total: 0, idle: 0, allocated: 0, unhealthy: 0, draining: 0, sellable: 0, staleNodes: 0 }
      map.set(g.cluster_ref, c)
    }
    c.nodes.push(g)
    c.total += g.total
    c.idle += g.idle
    c.allocated += g.allocated
    c.unhealthy += g.unhealthy
    c.draining += g.draining
    c.sellable += g.sellable
    if (!g.fresh) c.staleNodes += 1
  }
  return [...map.values()]
}

// ---- manual report -----------------------------------------------------------

export function emptyReportForm() {
  return {
    cluster_ref: '',
    withStorage: false,
    storage: {
      storage_class: 'vast', protocol: 'nfs', fabric: '', network_id: '', endpoint: '',
      capacity_total_gb: 0, capacity_free_gb: 0, throughput_mbps: 0, replication: 1, encrypted: false, reachable: true,
    },
    withNetwork: false,
    network: { fabric: 'ib', network_id: '', bandwidth_mbps: 0, healthy: true },
    withGPU: false,
    gpu: { node: '', model: '', memory_gb: 80, allocated: 0, unhealthy: 0, draining: 0, idle: 0 },
  }
}

function count(v, label) {
  if (v === '' || v === null || v === undefined) return 0
  const n = Number(v)
  if (!Number.isInteger(n) || n < 0) throw new FormError(`${label}必须是不小于 0 的整数`)
  return n
}

function text(v) {
  return String(v ?? '').trim()
}

// buildReport turns the form into the request body of POST /compute/inventory.
// A class that is not ticked is left out (JSON null on the server side), which
// the server reads as "no news about it" and leaves untouched. It never sends
// an empty array, which would mark everything of that class as lost.
export function buildReport(form) {
  const cluster = text(form.cluster_ref)
  if (!cluster) throw new FormError('请填写集群引用（cluster_ref）')
  if (!form.withStorage && !form.withNetwork && !form.withGPU) throw new FormError('至少勾选一类要上报的数据：GPU、存储或网络')
  const report = { cluster_ref: cluster }

  if (form.withStorage) {
    const s = form.storage
    const cls = text(s.storage_class)
    const proto = text(s.protocol)
    if (!cls || !proto) throw new FormError('存储需要填写存储类型和协议')
    const total = count(s.capacity_total_gb, '存储总量')
    const free = count(s.capacity_free_gb, '存储空闲量')
    if (free > total) throw new FormError('存储空闲量不能大于总量')
    report.storage = [{
      storage_class: cls,
      protocol: proto,
      fabric: text(s.fabric),
      network_id: text(s.network_id),
      endpoint: text(s.endpoint),
      capacity_total_gb: total,
      capacity_free_gb: free,
      throughput_mbps: count(s.throughput_mbps, '存储吞吐'),
      replication: Math.max(1, count(s.replication, '副本数') || 1),
      encrypted: !!s.encrypted,
      reachable: !!s.reachable,
    }]
  }

  if (form.withNetwork) {
    const n = form.network
    const fabric = text(n.fabric)
    if (!fabric) throw new FormError('网络需要填写 fabric，例如 ib')
    const bw = count(n.bandwidth_mbps, '带宽')
    if (bw <= 0) throw new FormError('带宽必须大于 0')
    report.network = [{ fabric, network_id: text(n.network_id), bandwidth_mbps: bw, healthy: !!n.healthy }]
  }

  if (form.withGPU) {
    const g = form.gpu
    const node = text(g.node)
    const model = text(g.model)
    if (!node || !model) throw new FormError('GPU 需要填写节点名和型号')
    const allocated = count(g.allocated, '占用卡数')
    const unhealthy = count(g.unhealthy, '不健康卡数')
    const draining = count(g.draining, '排空卡数')
    const idle = count(g.idle, '空闲卡数')
    const total = allocated + unhealthy + draining + idle
    if (total <= 0) throw new FormError('GPU 卡数合计必须大于 0')
    if (total > 1024) throw new FormError('单次手工上报最多 1024 张卡')
    const memory = count(g.memory_gb, '显存')
    const states = [
      ...Array(allocated).fill('allocated'),
      ...Array(unhealthy).fill('unhealthy'),
      ...Array(draining).fill('draining'),
      ...Array(idle).fill('idle'),
    ]
    // The id is derived from where the card sits, so reporting again describes
    // the same cards instead of inventing new ones.
    report.gpus = states.map((status, i) => ({
      device_uuid: `manual-${cluster}-${node}-${model}-${i + 1}`.replace(/\s+/g, '_'),
      node_name: node,
      model,
      memory_gb: memory,
      status,
    }))
  }
  return report
}

// parseReportJSON checks hand-written JSON: shape only, the server validates the rest.
export function parseReportJSON(raw) {
  const src = String(raw ?? '').trim()
  if (!src) throw new FormError('请粘贴要上报的 JSON')
  let report
  try {
    report = JSON.parse(src)
  } catch (e) {
    throw new FormError(`JSON 格式不对：${e.message}`)
  }
  if (!report || typeof report !== 'object' || Array.isArray(report)) throw new FormError('上报内容必须是一个 JSON 对象')
  if (!text(report.cluster_ref)) throw new FormError('请填写集群引用（cluster_ref）')
  for (const key of ['storage', 'network', 'gpus']) {
    if (report[key] !== undefined && report[key] !== null && !Array.isArray(report[key])) {
      throw new FormError(`${key} 必须是数组，或者不写（表示这类数据不上报）`)
    }
  }
  if (report.gpus) {
    for (const [i, g] of report.gpus.entries()) {
      if (!text(g?.device_uuid)) throw new FormError(`gpus[${i}] 缺少 device_uuid`)
    }
  }
  if (report.storage === undefined && report.network === undefined && report.gpus === undefined) {
    throw new FormError('storage、network、gpus 至少要有一类')
  }
  return report
}

// reportImpact lists, in plain words, what applying this report does.
// The server treats each class as a full snapshot of the cluster.
export function reportImpact(report) {
  const lines = []
  const cluster = report.cluster_ref
  const classes = [
    ['storage', '存储目标'],
    ['network', '网络 fabric'],
    ['gpus', 'GPU 卡'],
  ]
  for (const [key, label] of classes) {
    const list = report[key]
    if (list === undefined || list === null) {
      lines.push(`${label}：这次不上报，保持原样。`)
    } else if (list.length === 0) {
      lines.push(`${label}：空列表，集群 ${cluster} 现有的${label}会全部被标为不可达或不健康。`)
    } else {
      lines.push(`${label}：以这 ${list.length} 条为准整体替换集群 ${cluster} 的记录，没有出现在其中的会被标为不可达或不健康。`)
    }
  }
  if (Array.isArray(report.gpus) && report.gpus.length > 0) {
    lines.push(`计算池：集群 ${cluster} 里同型号计算池的容量会被改成“空闲 + 占用”的卡数，手填的容量不会保留。`)
  }
  lines.push('上报时间使用服务器当前时间；超过 1 分钟没有新上报，这些数据会显示为已过期。')
  return lines
}

export function hasEmptyClass(report) {
  return ['storage', 'network', 'gpus'].some((k) => Array.isArray(report[k]) && report[k].length === 0)
}
