import { describe, expect, it } from 'vitest'
import { FormError } from './form-error'
import {
  ageText, buildReport, emptyReportForm, gbText, gpuState, groupGPUByCluster, hasEmptyClass,
  mbpsText, parseReportJSON, reportImpact, staleCount, stateInfo,
} from './inventory-view'

describe('formatting', () => {
  it('ageText covers never, seconds, minutes, hours and days', () => {
    expect(ageText(-1)).toBe('从未上报')
    expect(ageText(undefined)).toBe('从未上报')
    expect(ageText(2)).toBe('刚刚')
    expect(ageText(12)).toBe('12 秒前')
    expect(ageText(59)).toBe('59 秒前')
    expect(ageText(60)).toBe('1 分钟前')
    expect(ageText(125)).toBe('2 分钟前')
    expect(ageText(7200)).toBe('2 小时前')
    expect(ageText(3 * 86400)).toBe('3 天前')
  })

  it('amounts keep the exact number so they can be checked by hand', () => {
    expect(gbText(1000)).toBe('1,000 GB')
    expect(gbText(700)).toBe('700 GB')
    expect(mbpsText(6500)).toBe('6,500 Mbps')
    expect(gbText(undefined)).toBe('0 GB')
  })

  it('stale rows are red and say they take no part in allocation', () => {
    expect(stateInfo('stale').label).toBe('已过期，不参与分配')
    expect(stateInfo('stale').tone).toBe('danger-badge')
    expect(stateInfo('ok').tone).toBe('on')
    expect(stateInfo('unreachable').label).toContain('不参与分配')
    expect(stateInfo('weird').tone).toBe('warn')
    expect(gpuState({ fresh: false }).label).toBe('已过期，不参与分配')
    expect(gpuState({ fresh: true }).label).toBe('正常')
  })

  it('staleCount counts rows whose fresh is false', () => {
    expect(staleCount([{ fresh: true }, { fresh: false }, { fresh: false }])).toBe(2)
    expect(staleCount(undefined)).toBe(0)
  })
})

describe('groupGPUByCluster', () => {
  it('sums nodes per cluster and counts stale nodes', () => {
    const g = (cluster_ref, node_name, o) => ({ cluster_ref, node_name, model: 'A100', total: 4, idle: 1, allocated: 2, unhealthy: 1, draining: 0, sellable: 1, fresh: true, ...o })
    const out = groupGPUByCluster([g('c1', 'a'), g('c1', 'b', { fresh: false, sellable: 0 }), g('c2', 'z')])
    expect(out.map((c) => c.cluster_ref)).toEqual(['c1', 'c2'])
    expect(out[0]).toMatchObject({ total: 8, idle: 2, allocated: 4, unhealthy: 2, sellable: 1, staleNodes: 1 })
    expect(out[0].nodes).toHaveLength(2)
    expect(groupGPUByCluster(undefined)).toEqual([])
  })
})

describe('buildReport', () => {
  const filled = () => {
    const f = emptyReportForm()
    f.cluster_ref = ' c1 '
    return f
  }

  it('needs a cluster and at least one class', () => {
    const f = emptyReportForm()
    expect(() => buildReport(f)).toThrow(FormError)
    f.cluster_ref = 'c1'
    expect(() => buildReport(f)).toThrow('至少勾选一类')
  })

  it('leaves unticked classes out entirely; never sends an empty array', () => {
    const f = filled()
    f.withStorage = true
    f.storage.capacity_total_gb = 100
    f.storage.capacity_free_gb = 40
    const r = buildReport(f)
    expect(r.cluster_ref).toBe('c1')
    expect('network' in r).toBe(false)
    expect('gpus' in r).toBe(false)
    expect(r.storage).toHaveLength(1)
    expect(r.storage[0]).toMatchObject({ storage_class: 'vast', protocol: 'nfs', capacity_total_gb: 100, capacity_free_gb: 40, reachable: true, replication: 1 })
    expect(hasEmptyClass(r)).toBe(false)
  })

  it('rejects free > total and other bad storage input', () => {
    const f = filled()
    f.withStorage = true
    f.storage.capacity_total_gb = 10
    f.storage.capacity_free_gb = 11
    expect(() => buildReport(f)).toThrow('空闲量不能大于总量')
    f.storage.capacity_free_gb = -1
    expect(() => buildReport(f)).toThrow('不小于 0 的整数')
    f.storage.capacity_free_gb = 1.5
    expect(() => buildReport(f)).toThrow('整数')
    f.storage.capacity_free_gb = 1
    f.storage.protocol = ' '
    expect(() => buildReport(f)).toThrow('存储类型和协议')
  })

  it('network needs a fabric and positive bandwidth', () => {
    const f = filled()
    f.withNetwork = true
    expect(() => buildReport(f)).toThrow('带宽必须大于 0')
    f.network.bandwidth_mbps = 10000
    f.network.network_id = 'pk1'
    expect(buildReport(f).network).toEqual([{ fabric: 'ib', network_id: 'pk1', bandwidth_mbps: 10000, healthy: true }])
    f.network.fabric = ''
    expect(() => buildReport(f)).toThrow('fabric')
  })

  it('gpu cards get stable ids and the requested state counts', () => {
    const f = filled()
    f.withGPU = true
    f.gpu.node = 'n1'
    f.gpu.model = 'A100'
    f.gpu.allocated = 2
    f.gpu.idle = 3
    f.gpu.unhealthy = 1
    f.gpu.draining = 1
    const a = buildReport(f)
    const b = buildReport(f)
    expect(a.gpus).toHaveLength(7)
    expect(a.gpus.map((g) => g.device_uuid)).toEqual(b.gpus.map((g) => g.device_uuid))
    expect(new Set(a.gpus.map((g) => g.device_uuid)).size).toBe(7)
    const by = (s) => a.gpus.filter((g) => g.status === s).length
    expect([by('allocated'), by('unhealthy'), by('draining'), by('idle')]).toEqual([2, 1, 1, 3])
    expect(a.gpus[0]).toMatchObject({ node_name: 'n1', model: 'A100', memory_gb: 80 })
    expect(a.gpus.every((g) => g.device_uuid.startsWith('manual-c1-n1-A100-'))).toBe(true)
  })

  it('gpu: needs node, model and at least one card; caps the card count', () => {
    const f = filled()
    f.withGPU = true
    expect(() => buildReport(f)).toThrow('节点名和型号')
    f.gpu.node = 'n1'
    f.gpu.model = 'A100'
    expect(() => buildReport(f)).toThrow('合计必须大于 0')
    f.gpu.idle = 2000
    expect(() => buildReport(f)).toThrow('1024')
  })
})

describe('parseReportJSON', () => {
  it('accepts a normal report', () => {
    const r = parseReportJSON('{"cluster_ref":"c1","gpus":[{"device_uuid":"g1"}]}')
    expect(r.cluster_ref).toBe('c1')
  })

  it('explains what is wrong', () => {
    expect(() => parseReportJSON('')).toThrow('请粘贴')
    expect(() => parseReportJSON('{oops')).toThrow('JSON 格式不对')
    expect(() => parseReportJSON('[]')).toThrow('JSON 对象')
    expect(() => parseReportJSON('{"storage":[]}')).toThrow('cluster_ref')
    expect(() => parseReportJSON('{"cluster_ref":"c1"}')).toThrow('至少要有一类')
    expect(() => parseReportJSON('{"cluster_ref":"c1","storage":{}}')).toThrow('必须是数组')
    expect(() => parseReportJSON('{"cluster_ref":"c1","gpus":[{"model":"A100"}]}')).toThrow('gpus[0] 缺少 device_uuid')
  })

  it('null means not reported and is allowed next to a real class', () => {
    const r = parseReportJSON('{"cluster_ref":"c1","storage":null,"network":[{"fabric":"ib"}]}')
    expect(r.storage).toBeNull()
  })
})

describe('reportImpact', () => {
  it('says what a full snapshot does, and flags an empty list', () => {
    const lines = reportImpact({ cluster_ref: 'c1', storage: [{}, {}], network: [], gpus: undefined })
    expect(lines.find((l) => l.startsWith('存储目标'))).toContain('这 2 条为准整体替换')
    expect(lines.find((l) => l.startsWith('网络 fabric'))).toContain('空列表')
    expect(lines.find((l) => l.startsWith('GPU 卡'))).toContain('不上报')
    expect(hasEmptyClass({ network: [] })).toBe(true)
    expect(hasEmptyClass({ network: null })).toBe(false)
  })

  it('warns that a GPU report rewrites pool capacity', () => {
    expect(reportImpact({ cluster_ref: 'c1', gpus: [{}] }).join('\n')).toContain('计算池')
    expect(reportImpact({ cluster_ref: 'c1', storage: [{}] }).join('\n')).not.toContain('计算池')
  })
})
