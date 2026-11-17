import { describe, expect, it } from 'vitest'
import { clusterOptions, gpuHealth, modelCheck, modelOptions, poolChanges, poolImpact, refCounts } from './pool-view'

const summary = (groups) => ({ gpu: { groups } })
const g = (cluster_ref, model, extra = {}) => ({ cluster_ref, model, node_name: 'n1', total: 2, idle: 1, allocated: 1, unhealthy: 0, draining: 0, fresh: true, age_sec: 5, ...extra })

describe('clusterOptions / modelOptions', () => {
  const s = summary([g('c1', 'A100'), g('c1', 'H100'), g('c2', 'L40')])
  const pools = [{ cluster_ref: 'c3', gpu_type: 'sim-A100' }]

  it('offers the reported clusters plus the ones pools already use, without repeats', () => {
    expect(clusterOptions(s, pools)).toEqual(['c1', 'c2', 'c3'])
    expect(clusterOptions(summary([g('C1', 'A'), g('c1', 'A')]), [])).toEqual(['C1'])
    expect(clusterOptions(null, [{ cluster_ref: 'x' }])).toEqual(['x'])
    expect(clusterOptions(null, null)).toEqual([])
  })

  it('offers the models of the chosen cluster, or every reported model', () => {
    expect(modelOptions(s, [], 'c1')).toEqual(['A100', 'H100'])
    expect(modelOptions(s, [], 'c2')).toEqual(['L40'])
    expect(modelOptions(s, [], '')).toEqual(['A100', 'H100', 'L40'])
    // a cluster that reports nothing falls back to everything that is reported
    expect(modelOptions(s, [], 'nowhere')).toEqual(['A100', 'H100', 'L40'])
    expect(modelOptions(null, [], 'c1')).toEqual([])
  })
})

describe('modelCheck', () => {
  const s = summary([g('c1', 'A100'), g('c1', 'H100')])

  it('is quiet when there is nothing to compare with', () => {
    expect(modelCheck({ cluster: 'c1', model: 'A100' }, null).level).toBe('none')
    expect(modelCheck({ cluster: '', model: 'A100' }, s).level).toBe('none')
    expect(modelCheck({ cluster: 'c1', model: '  ' }, s).level).toBe('none')
  })

  it('accepts a reported model, ignoring case and spaces (the server matches the same way)', () => {
    expect(modelCheck({ cluster: 'c1', model: 'A100' }, s).level).toBe('ok')
    expect(modelCheck({ cluster: ' C1 ', model: ' a100 ' }, s).level).toBe('ok')
  })

  it('warns, and names what the cluster does report, when the model is not in the report', () => {
    const r = modelCheck({ cluster: 'c1', model: 'sim-A100' }, s)
    expect(r.level).toBe('warn')
    expect(r.message).toContain('sim-A100')
    expect(r.message).toContain('A100')
    expect(r.message).toContain('H100')
    expect(r.message).toContain('不会随上报更新')
  })

  it('says so when the cluster reports nothing at all', () => {
    const r = modelCheck({ cluster: 'c9', model: 'A100' }, s)
    expect(r.level).toBe('warn')
    expect(r.message).toContain('c9')
    expect(r.message).toContain('没有 GPU 上报')
  })
})

describe('gpuHealth', () => {
  it('has no state without reports', () => {
    expect(gpuHealth(null).state).toBe('none')
    expect(gpuHealth(summary([])).state).toBe('none')
  })

  it('adds the nodes up and reports the newest report age', () => {
    const h = gpuHealth(summary([g('c1', 'A', { age_sec: 30 }), g('c1', 'B', { age_sec: 4, idle: 2, allocated: 0 })]))
    expect(h).toMatchObject({ state: 'ok', total: 4, idle: 3, allocated: 1, unhealthy: 0, draining: 0, staleNodes: 0, ageSec: 4 })
  })

  it('unhealthy cards are bad, stale reports and draining cards are a warning', () => {
    expect(gpuHealth(summary([g('c1', 'A', { unhealthy: 1 }), g('c1', 'B', { fresh: false })])).state).toBe('bad')
    expect(gpuHealth(summary([g('c1', 'A', { fresh: false })])).state).toBe('warn')
    expect(gpuHealth(summary([g('c1', 'A', { draining: 1 })])).state).toBe('warn')
    expect(gpuHealth(summary([g('c1', 'A', { fresh: false })])).staleNodes).toBe(1)
  })
})

describe('refCounts', () => {
  it('counts compute SKUs per pool, and the ones on sale', () => {
    const m = refCounts([
      { resource_type: 'compute', status: 'on_sale', spec: { pool_id: 1 } },
      { resource_type: 'compute', status: 'off_sale', spec: { pool_id: 1 } },
      { resource_type: 'compute', status: 'on_sale', spec: { pool_id: 2 } },
      { resource_type: 'storage', status: 'on_sale', spec: { pool_id: 1 } }, // not a GPU SKU
      { resource_type: 'compute', status: 'on_sale', spec: {} },
      { resource_type: 'compute', status: 'on_sale' },
      null,
    ])
    expect(m.get(1)).toEqual({ total: 2, onSale: 1 })
    expect(m.get(2)).toEqual({ total: 1, onSale: 1 })
    expect(m.size).toBe(2)
    expect(refCounts(null).size).toBe(0)
  })
})

describe('poolChanges / poolImpact', () => {
  const before = { name: 'p', cluster_ref: 'c1', gpu_type: 'A100', capacity: 8, used: 5, idle_ttl_sec: 0, status: 'active' }

  it('lists only what changed, and nothing for an untouched pool', () => {
    expect(poolChanges(before, { ...before })).toEqual([])
    expect(poolChanges(before, { ...before, name: ' p ', capacity: '8' })).toEqual([])
    const rows = poolChanges(before, { ...before, capacity: 4, status: 'maintenance', idle_ttl_sec: 60 })
    expect(rows.map((r) => r.label)).toEqual(['卡数容量', '闲置回收 TTL', '状态'])
    expect(rows[2]).toEqual({ label: '状态', from: '可用', to: '维护' })
  })

  it('explains what the change means', () => {
    const after = { ...before, capacity: 2, status: 'maintenance', cluster_ref: 'c2' }
    const lines = poolImpact(before, after, poolChanges(before, after))
    expect(lines.join('\n')).toContain('卡数容量：8 → 2')
    expect(lines.join('\n')).toContain('低于已占用的 5 张')
    expect(lines.join('\n')).toContain('维护中的池不会再被分配')
    expect(lines.join('\n')).toContain('集群或型号变了')
  })

  it('does not warn about the used cards when the new capacity still covers them', () => {
    const after = { ...before, capacity: 16 }
    expect(poolImpact(before, after, poolChanges(before, after)).join('\n')).not.toContain('低于已占用')
  })
})
