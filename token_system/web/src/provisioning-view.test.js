import { describe, expect, it } from 'vitest'
import {
  BATCH_RETRY_CONCURRENCY, MAX_BATCH_RETRY, PAGE_SIZE,
  buildQuery, canRetry, compensateLabel, durationText, filterProblem, formatDuration, jobClass, jobLabel, needsPolling,
  pageCount, runLimited, skuSummary, statsCards, stepClass, stepDuration, stepStatusLabel, stepTitle,
} from './provisioning-view'

const empty = () => ({ statuses: [], tenant_id: '', q: '', from: '', to: '' })

describe('buildQuery', () => {
  it('an untouched form sends only the paging', () => {
    expect(buildQuery(empty(), 1)).toBe('page=1&page_size=20')
  })

  it('sends the chosen status list, tenant and search text', () => {
    const q = new URLSearchParams(buildQuery({ ...empty(), statuses: ['FAILED', 'PARTIAL'], tenant_id: 9, q: ' ORD-1 ' }, 3))
    expect(q.get('status')).toBe('FAILED,PARTIAL')
    expect(q.get('tenant_id')).toBe('9')
    expect(q.get('q')).toBe('ORD-1')
    expect(q.get('page')).toBe('3')
  })

  it('drops values that are not job statuses', () => {
    const q = new URLSearchParams(buildQuery({ ...empty(), statuses: ['FAILED', 'DROP TABLE'] }, 1))
    expect(q.get('status')).toBe('FAILED')
    expect(new URLSearchParams(buildQuery({ ...empty(), statuses: ['nope'] }, 1)).has('status')).toBe(false)
  })

  it('turns the date range into the start of the first day and the start of the day after the last', () => {
    const q = new URLSearchParams(buildQuery({ ...empty(), from: '2026-11-01', to: '2026-11-07' }, 1))
    expect(new Date(q.get('from')).getTime()).toBe(new Date(2026, 10, 1).getTime())
    expect(new Date(q.get('to')).getTime()).toBe(new Date(2026, 10, 8).getTime())
  })

  it('the upper bound rolls over a month end', () => {
    const q = new URLSearchParams(buildQuery({ ...empty(), to: '2026-11-30' }, 1))
    expect(new Date(q.get('to')).getTime()).toBe(new Date(2026, 11, 1).getTime())
    expect(q.has('from')).toBe(false)
  })

  it('ignores malformed dates and a page below 1', () => {
    const q = new URLSearchParams(buildQuery({ ...empty(), from: 'soon', to: '2026-13-45x' }, 0))
    expect(q.has('from')).toBe(false)
    expect(q.has('to')).toBe(false)
    expect(q.get('page')).toBe('1')
  })
})

describe('filterProblem', () => {
  it('rejects an end date before the start date', () => {
    expect(filterProblem({ ...empty(), from: '2026-11-08', to: '2026-11-01' })).toContain('结束日期')
  })
  it('accepts equal dates, a single bound and nothing', () => {
    expect(filterProblem({ ...empty(), from: '2026-11-08', to: '2026-11-08' })).toBe('')
    expect(filterProblem({ ...empty(), from: '2026-11-08' })).toBe('')
    expect(filterProblem(empty())).toBe('')
  })
})

describe('statsCards', () => {
  it('sums the statuses the way the cards describe them', () => {
    const c = statsCards({ total: 110, by_status: { PENDING: 1, PROVISIONING: 2, ACTIVE: 100, FAILED: 4, ROLLED_BACK: 2, PARTIAL: 1 } })
    expect(c).toEqual({ running: 3, active: 100, failed: 7, total: 110 })
  })
  it('tolerates a missing or partial answer', () => {
    expect(statsCards(null)).toEqual({ running: 0, active: 0, failed: 0, total: 0 })
    expect(statsCards({ by_status: { ACTIVE: 2 } }).active).toBe(2)
  })
})

describe('needsPolling', () => {
  it('is on while the stats or the visible rows show unfinished work', () => {
    expect(needsPolling({ by_status: { PROVISIONING: 1 } }, [])).toBe(true)
    expect(needsPolling(null, [{ status: 'PENDING' }])).toBe(true)
  })
  it('is off when everything is settled', () => {
    expect(needsPolling({ by_status: { ACTIVE: 5, FAILED: 2, PARTIAL: 1 } }, [{ status: 'ACTIVE' }, { status: 'FAILED' }])).toBe(false)
    expect(needsPolling(null, [])).toBe(false)
  })
})

describe('labels and retry rule', () => {
  it('labels every job status and passes unknown ones through', () => {
    expect(['PENDING', 'PROVISIONING', 'ACTIVE', 'FAILED', 'ROLLED_BACK', 'PARTIAL'].map(jobLabel)).toEqual(['等待', '开通中', '已开通', '失败', '已回滚', '部分回滚'])
    expect(jobLabel('WEIRD')).toBe('WEIRD')
  })
  it('colours success, trouble and waiting differently', () => {
    expect(jobClass('ACTIVE')).toBe('on')
    expect(jobClass('FAILED')).toBe('danger-badge')
    expect(jobClass('PARTIAL')).toBe('danger-badge')
    expect(jobClass('PROVISIONING')).toBe('warn')
  })
  it('only jobs that ended badly can be retried', () => {
    expect(['FAILED', 'ROLLED_BACK', 'PARTIAL'].every((status) => canRetry({ status }))).toBe(true)
    expect(['PENDING', 'PROVISIONING', 'ACTIVE'].some((status) => canRetry({ status }))).toBe(false)
    expect(canRetry(null)).toBe(false)
  })
})

describe('skuSummary', () => {
  it('names the plan items and shows a quantity above one', () => {
    const job = { plan: [{ sku_code: 'gpu-a', name: 'GPU 推理', quantity: '2' }, { sku_code: 'st-1', quantity: '1' }] }
    expect(skuSummary(job)).toBe('GPU 推理 ×2、st-1')
  })
  it('shortens a long list', () => {
    const plan = ['a', 'b', 'c', 'd', 'e'].map((c) => ({ sku_code: c }))
    expect(skuSummary({ plan })).toBe('a、b、c 等 5 项')
  })
  it('falls back to the instances, and to nothing', () => {
    expect(skuSummary({ instances: [{ sku_code: 'x', sku_name: '存储 X' }, { sku_code: 'y' }] })).toBe('存储 X、y')
    expect(skuSummary({ plan: 'not an array' })).toBe('')
    expect(skuSummary({})).toBe('')
  })
})

describe('durations', () => {
  it('formats short and long spans', () => {
    expect(formatDuration(400)).toBe('<1 秒')
    expect(formatDuration(42_000)).toBe('42 秒')
    expect(formatDuration(95_000)).toBe('1 分 35 秒')
    expect(formatDuration(3_900_000)).toBe('1 时 5 分')
    expect(formatDuration(-5)).toBe('')
  })
  it('start to finish, "进行中" without a finish, empty without a start', () => {
    expect(durationText({ started_at: '2026-11-12T10:00:00Z', finished_at: '2026-11-12T10:00:42Z' })).toBe('42 秒')
    expect(durationText({ started_at: '2026-11-12T10:00:00Z' })).toBe('进行中')
    expect(durationText({})).toBe('')
  })
})

describe('pageCount', () => {
  it('is at least one page', () => {
    expect(pageCount(0)).toBe(1)
    expect(pageCount(20)).toBe(1)
    expect(pageCount(21)).toBe(2)
    expect(pageCount(65, PAGE_SIZE)).toBe(4)
  })
})

describe('runLimited', () => {
  it('never runs more than the limit at once, attempts everything and keeps order', async () => {
    let inFlight = 0
    let peak = 0
    const results = await runLimited([1, 2, 3, 4, 5, 6, 7], 2, async (n) => {
      inFlight++
      peak = Math.max(peak, inFlight)
      await new Promise((r) => setTimeout(r, 5))
      inFlight--
      if (n === 3) throw new Error('boom')
      return n * 10
    })
    expect(peak).toBe(2)
    expect(results.map((r) => r.ok)).toEqual([true, true, false, true, true, true, true])
    expect(results[0].value).toBe(10)
    expect(results[2].error.message).toBe('boom')
  })
  it('handles an empty list', async () => {
    expect(await runLimited([], 2, async () => 1)).toEqual([])
  })
  it('the page limits are the ones the plan asks for', () => {
    expect(MAX_BATCH_RETRY).toBe(10)
    expect(BATCH_RETRY_CONCURRENCY).toBeLessThanOrEqual(2)
  })
})

describe('saga steps', () => {
  it('labels the step status, the compensation and the title', () => {
    expect(['running', 'succeeded', 'failed'].map(stepStatusLabel)).toEqual(['进行中', '成功', '失败'])
    expect(stepClass('succeeded')).toBe('on')
    expect(stepClass('failed')).toBe('danger-badge')
    expect(compensateLabel('succeeded')).toBe('已补偿')
    expect(compensateLabel('failed')).toBe('补偿失败')
    expect(compensateLabel('')).toBe('')
    expect(stepTitle({ name: 'GPU 推理', resource_type: 'compute' })).toBe('GPU 推理（GPU）')
    expect(stepTitle({ name: '网络', resource_type: 'network' })).toBe('网络')
    expect(stepTitle({ name: '选择集群', kind: 'cluster' })).toBe('选择集群')
  })

  it('times a finished step and says a step with no end is still running', () => {
    expect(stepDuration({ started_at: '2026-11-18T02:00:00Z', finished_at: '2026-11-18T02:00:02Z' })).toBe('2 秒')
    expect(stepDuration({ started_at: '2026-11-18T02:00:00Z' })).toBe('进行中')
    expect(stepDuration({})).toBe('')
  })
})
