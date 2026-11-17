import { describe, expect, it } from 'vitest'
import {
  FORCE_REASON_MIN, buildOverviewQuery, canOfferForceRelease, canOfferJobForceRelease, canOfferRetry, emptyOverviewFilters,
  forceBody, forceFormProblem, forceReleasePath, impactLines, isOverviewFiltered, statusGroupStatuses,
} from './force-release'

describe('forceReleasePath', () => {
  it('points a job at /provisioning and an instance at /resources, with the id encoded', () => {
    expect(forceReleasePath('job', 'PRV1')).toBe('/api/v1/provisioning/PRV1/force-release')
    expect(forceReleasePath('instance', 'ri 1/x')).toBe('/api/v1/resources/ri%201%2Fx/force-release')
  })
})

describe('which rows offer the buttons', () => {
  it('offers retry and force release on stuck instances only', () => {
    for (const status of ['FAILED', 'COMPENSATE']) {
      const inst = { status, provisioning_id: 'P1' }
      expect(canOfferForceRelease(inst)).toBe(true)
      expect(canOfferRetry(inst)).toBe(true)
    }
    for (const status of ['RUNNING', 'CREATING', 'RELEASED']) {
      expect(canOfferForceRelease({ status, provisioning_id: 'P1' })).toBe(false)
      expect(canOfferRetry({ status, provisioning_id: 'P1' })).toBe(false)
    }
    expect(canOfferRetry({ status: 'FAILED' })).toBe(false) // nothing to retry without a job
  })

  it('offers force release on a job that ended badly, never on active or running ones', () => {
    expect(canOfferJobForceRelease({ status: 'FAILED', instances: [] })).toBe(true)
    expect(canOfferJobForceRelease({ status: 'PARTIAL' })).toBe(true)
    expect(canOfferJobForceRelease({ status: 'ROLLED_BACK', instances: [{ status: 'RELEASED' }] })).toBe(false)
    expect(canOfferJobForceRelease({ status: 'ROLLED_BACK', instances: [{ status: 'FAILED' }] })).toBe(true)
    for (const status of ['ACTIVE', 'PENDING', 'PROVISIONING']) expect(canOfferJobForceRelease({ status, instances: [] })).toBe(false)
    expect(canOfferJobForceRelease(null)).toBe(false)
  })
})

describe('overview query', () => {
  it('asks for the abnormal rows by default', () => {
    const q = new URLSearchParams(buildOverviewQuery(emptyOverviewFilters(), 1, 20))
    expect(q.get('status')).toBe('FAILED,COMPENSATE')
    expect(q.get('page')).toBe('1')
    expect(q.get('page_size')).toBe('20')
    expect(q.has('sku_code')).toBe(false)
  })

  it('sends every filter that is set, trimmed, and leaves empty ones out', () => {
    const q = new URLSearchParams(buildOverviewQuery({
      group: 'running', resource_type: 'compute', tenant_id: 9, sku_code: ' gpu-a ', cluster: 'cl-east', q: ' ORD1 ',
    }, 3, 50))
    expect(Object.fromEntries(q)).toEqual({
      page: '3', page_size: '50', status: 'RUNNING', resource_type: 'compute', tenant_id: '9', sku_code: 'gpu-a', cluster: 'cl-east', q: 'ORD1',
    })
    const all = new URLSearchParams(buildOverviewQuery({ group: 'all', sku_code: '  ' }, 0, 20))
    expect(all.has('status')).toBe(false)
    expect(all.has('sku_code')).toBe(false)
    expect(all.get('page')).toBe('1')
  })

  it('knows when the list is filtered', () => {
    expect(isOverviewFiltered(emptyOverviewFilters())).toBe(false)
    expect(isOverviewFiltered({ ...emptyOverviewFilters(), group: 'all' })).toBe(true)
    expect(isOverviewFiltered({ ...emptyOverviewFilters(), cluster: 'x' })).toBe(true)
    expect(statusGroupStatuses('nope')).toEqual([])
  })
})

describe('impact lines', () => {
  it('says what is released (the no-refund hint is its own line in the dialog)', () => {
    const lines = impactLines({ totals: { to_release: 2, already_released: 1, gpu_count: 4, capacity_gb: 500, bandwidth_mbps: 100, holds: 2 } })
    const text = lines.join('\n')
    expect(text).toContain('2 个实例')
    expect(text).toContain('4 张 GPU')
    expect(text).toContain('500 GB')
    expect(text).toContain('100 Mbps')
    expect(text).toContain('2 条库存占用')
  })

  it('leaves out what is zero', () => {
    const text = impactLines({ totals: { to_release: 1 } }).join('\n')
    expect(text).not.toContain('GPU')
    expect(text).not.toContain('库存占用')
  })
})

describe('form check and body', () => {
  const ok = { reason: '供应商回调丢失，资源长期占用', ticket: 'T-1', confirm: 'PRV1', expected: 'PRV1' }

  it('accepts a complete form', () => {
    expect(forceFormProblem(ok)).toBe('')
  })

  it('wants a reason of at least ten characters (characters, not bytes)', () => {
    expect(forceFormProblem({ ...ok, reason: '太短了' })).toContain(String(FORCE_REASON_MIN))
    expect(forceFormProblem({ ...ok, reason: '   ' })).not.toBe('')
    expect(forceFormProblem({ ...ok, reason: '一二三四五六七八九十' })).toBe('')
    expect(forceFormProblem({ ...ok, reason: '一二三四五六七八九' })).not.toBe('')
  })

  it('wants the id typed exactly and a ticket that fits', () => {
    expect(forceFormProblem({ ...ok, confirm: 'PRV2' })).toContain('PRV1')
    expect(forceFormProblem({ ...ok, confirm: '' })).not.toBe('')
    expect(forceFormProblem({ ...ok, confirm: ' PRV1 ' })).toBe('')
    expect(forceFormProblem({ ...ok, ticket: 'x'.repeat(65) })).not.toBe('')
    expect(forceFormProblem({ ...ok, expected: '', confirm: '' })).not.toBe('')
  })

  it('builds the body, with the ticket only when there is one', () => {
    expect(forceBody({ reason: ' 原因原因原因原因原因 ', ticket: ' T-9 ', confirm: ' PRV1 ' })).toEqual({ confirm: 'PRV1', reason: '原因原因原因原因原因', ticket_no: 'T-9' })
    expect(forceBody({ reason: 'r', ticket: '  ', confirm: 'a' })).toEqual({ confirm: 'a', reason: 'r' })
  })
})
