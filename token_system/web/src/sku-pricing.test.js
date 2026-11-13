import { describe, expect, it } from 'vitest'
import {
  annotatePlans, buildPriceBody, currencyNote, currentPlan, effectiveFromBody, fallbackAfterRetire,
  formFromPlan, latestRate, platformPlans, previewAmount, priceOverviewRows, priceStatusLabel,
  priceStatusOf, priceStatusTone, publishBody, trimZeros, validatePriceForm,
} from './sku-pricing'

const NOW = Date.parse('2026-11-12T12:00:00Z')
const at = (offsetMs) => new Date(NOW + offsetMs).toISOString()
const plan = (o) => ({ id: 1, version: 1, status: 'published', currency: 'CNY', unit_price: '10.00000000', effective_from: at(-3600_000), ...o })

describe('price status', () => {
  it('labels and tones all four values distinctly', () => {
    const labels = ['published', 'scheduled', 'expired', 'unpublished'].map(priceStatusLabel)
    expect(labels).toEqual(['已发布', '即将生效', '已过期', '未发布'])
    expect(new Set(labels).size).toBe(4)
    expect(priceStatusTone('published')).toBe('tone-available')
    expect(priceStatusTone('whatever')).toBe('warn')
  })

  it('reads price_status, and falls back to the attached price for old responses', () => {
    expect(priceStatusOf({ price_status: 'scheduled' })).toBe('scheduled')
    expect(priceStatusOf({ price: { has_published: true } })).toBe('published')
    expect(priceStatusOf({ price: { has_published: false } })).toBe('unpublished')
    expect(priceStatusOf({ price_status: 'bogus', price: { has_published: true } })).toBe('published')
    expect(priceStatusOf(null)).toBe('unpublished')
  })
})

describe('versions', () => {
  it('keeps platform versions only', () => {
    expect(platformPlans({ items: [plan({ id: 1 }), plan({ id: 2, tenant_id: 9 }), plan({ id: 3, tenant_id: 0 })] }).map((p) => p.id)).toEqual([1, 3])
    expect(platformPlans(undefined)).toEqual([])
  })

  it('picks the version in force like the server: latest effective_from not in the future, then highest version', () => {
    const plans = [
      plan({ id: 1, version: 1, effective_from: at(-7200_000) }),
      plan({ id: 2, version: 2, effective_from: at(-3600_000) }),
      plan({ id: 3, version: 3, effective_from: at(3600_000) }), // not yet
      plan({ id: 4, version: 4, status: 'retired', effective_from: at(-60_000) }),
      plan({ id: 5, version: 5, status: 'draft', effective_from: undefined }),
    ]
    expect(currentPlan(plans, NOW).id).toBe(2)
    // effective_from boundary: exactly now is in force, one ms later is not
    expect(currentPlan([plan({ id: 7, effective_from: at(0) })], NOW).id).toBe(7)
    expect(currentPlan([plan({ id: 7, effective_from: at(1) })], NOW)).toBeNull()
    // same effective_from: the higher version wins
    const tie = [plan({ id: 8, version: 1, effective_from: at(-1000) }), plan({ id: 9, version: 2, effective_from: at(-1000) })]
    expect(currentPlan(tie, NOW).id).toBe(9)
  })

  it('annotates every phase and sorts newest first', () => {
    const plans = [
      plan({ id: 1, version: 1, effective_from: at(-7200_000) }),
      plan({ id: 2, version: 2, effective_from: at(-3600_000) }),
      plan({ id: 3, version: 3, effective_from: at(3600_000) }),
      plan({ id: 4, version: 4, status: 'retired' }),
      plan({ id: 5, version: 5, status: 'draft', effective_from: undefined }),
    ]
    const out = annotatePlans(plans, NOW)
    expect(out.map((p) => p.version)).toEqual([5, 4, 3, 2, 1])
    expect(out.map((p) => p.phase)).toEqual(['draft', 'retired', 'scheduled', 'current', 'superseded'])
  })

  it('treats effective_to as exclusive and falls back to the version underneath', () => {
    const base = plan({ id: 1, version: 1, effective_from: at(-7200_000) })
    const promo = (end) => plan({ id: 2, version: 2, effective_from: at(-3600_000), effective_to: at(end) })
    // end still ahead: the promo wins; end exactly now or past: the base is back
    expect(currentPlan([base, promo(1)], NOW).id).toBe(2)
    expect(currentPlan([base, promo(0)], NOW).id).toBe(1)
    expect(currentPlan([base, promo(-1000)], NOW).id).toBe(1)
    // nothing underneath: no price at all
    expect(currentPlan([promo(0)], NOW)).toBeNull()
    const out = annotatePlans([base, promo(-1000)], NOW)
    expect(out.map((p) => p.phase)).toEqual(['ended', 'current'])
    expect(fallbackAfterRetire([base, promo(1)], promo(1), NOW).id).toBe(1)
  })

  it('says what a retire falls back to', () => {
    const plans = [
      plan({ id: 1, version: 1, effective_from: at(-7200_000) }),
      plan({ id: 2, version: 2, effective_from: at(-3600_000) }),
    ]
    expect(fallbackAfterRetire(plans, plans[1], NOW).id).toBe(1)
    expect(fallbackAfterRetire(plans, plans[0], NOW).id).toBe(2)
    expect(fallbackAfterRetire([plans[1]], plans[1], NOW)).toBeNull()
  })
})

describe('draft form', () => {
  it('validates price and currency', () => {
    const ok = { unit_price: '10', currency: 'CNY', effective_from: '' }
    expect(validatePriceForm(ok)).toBe('')
    expect(validatePriceForm({ ...ok, unit_price: '' })).toContain('单价')
    expect(validatePriceForm({ ...ok, unit_price: 'abc' })).toContain('数字')
    expect(validatePriceForm({ ...ok, unit_price: '-1' })).toContain('数字')
    expect(validatePriceForm({ ...ok, unit_price: '1.123456789' })).toContain('8 位')
    expect(validatePriceForm({ ...ok, unit_price: '0' })).toContain('大于 0')
    expect(validatePriceForm({ ...ok, unit_price: '0.00000001' })).toBe('')
    expect(validatePriceForm({ ...ok, currency: 'RMB1' })).toContain('币种')
    expect(validatePriceForm({ ...ok, effective_from: 'not a date' })).toContain('生效时间')
  })

  it('validates the optional end of the window', () => {
    const now = Date.parse('2026-11-12T12:00:00')
    const ok = { unit_price: '10', currency: 'CNY', effective_from: '', effective_to: '' }
    expect(validatePriceForm(ok, now)).toBe('')
    expect(validatePriceForm({ ...ok, effective_to: '2026-11-13T12:00' }, now)).toBe('')
    expect(validatePriceForm({ ...ok, effective_to: 'nope' }, now)).toContain('失效时间格式')
    // not after now (the boundary itself is refused, as on the server)
    expect(validatePriceForm({ ...ok, effective_to: '2026-11-12T12:00' }, now)).toContain('晚于')
    expect(validatePriceForm({ ...ok, effective_to: '2026-11-11T12:00' }, now)).toContain('晚于')
    // must come after the start
    expect(validatePriceForm({ ...ok, effective_from: '2026-11-20T00:00', effective_to: '2026-11-19T00:00' }, now)).toContain('晚于生效时间')
    expect(validatePriceForm({ ...ok, effective_from: '2026-11-20T00:00', effective_to: '2026-11-20T00:00' }, now)).toContain('晚于生效时间')
    expect(validatePriceForm({ ...ok, effective_from: '2026-11-20T00:00', effective_to: '2026-11-21T00:00' }, now)).toBe('')
  })

  it('builds the publish body with start and end only when they are set', () => {
    expect(publishBody({ effective_from: '', effective_to: '' })).toEqual({})
    expect(publishBody(undefined)).toEqual({})
    const b = publishBody({ effective_from: '2026-12-01T08:30', effective_to: '2026-12-31T08:30' })
    expect(Date.parse(b.effective_from)).toBe(Date.parse('2026-12-01T08:30'))
    expect(Date.parse(b.effective_to)).toBe(Date.parse('2026-12-31T08:30'))
    expect(Object.keys(publishBody({ effective_to: '2026-12-31T08:30' }))).toEqual(['effective_to'])
  })

  it('builds the request body from the SKU, not from user-typed units', () => {
    const sku = { sku_code: 'sto-1', bill_unit: 'gb_month' }
    expect(buildPriceBody(sku, { unit_price: ' 10 ', currency: 'cny' }, '')).toEqual({
      public_model: 'sto-1', sku_code: 'sto-1', currency: 'CNY', input_price: '0', output_price: '0', unit_price: '10',
    })
    // the version counter is per public_model: keep the one earlier versions use
    expect(buildPriceBody(sku, { unit_price: '1', currency: 'CNY' }, 'old-name').public_model).toBe('old-name')
    // media units are sent so the server prices per image / second / 10k chars
    expect(buildPriceBody({ sku_code: 'img', bill_unit: 'image' }, { unit_price: '1', currency: 'CNY' }).bill_unit).toBe('image')
  })

  it('converts the datetime-local value for publishing', () => {
    expect(effectiveFromBody('')).toEqual({})
    expect(effectiveFromBody('nope')).toEqual({})
    const body = effectiveFromBody('2026-12-01T08:30')
    expect(Date.parse(body.effective_from)).toBe(Date.parse('2026-12-01T08:30'))
  })

  it('refills the form from a draft', () => {
    expect(formFromPlan(plan({ id: 3, unit_price: '12.50000000', currency: 'USD' }))).toEqual({ id: 3, unit_price: '12.5', currency: 'USD', effective_from: '', effective_to: '' })
  })

  it('trims trailing zeros only after a decimal point', () => {
    expect(trimZeros('10.00000000')).toBe('10')
    expect(trimZeros('0.00010000')).toBe('0.0001')
    expect(trimZeros('100')).toBe('100')
    expect(trimZeros(undefined)).toBe('')
  })
})

describe('quote preview', () => {
  it('multiplies exactly with decimals', () => {
    expect(previewAmount('10', '3')).toBe('30')
    expect(previewAmount('0.0001', '3600')).toBe('0.36')
    expect(previewAmount('0.1', '0.2')).toBe('0.02') // not 0.020000000000000004
    expect(previewAmount('19.99', '3')).toBe('59.97')
    expect(previewAmount('1.00000001', '1')).toBe('1.00000001')
  })

  it('rounds half up at 8 places and rejects bad input', () => {
    expect(previewAmount('0.00000001', '0.5')).toBe('0.00000001')
    expect(previewAmount('0.00000001', '0.4')).toBe('0')
    expect(previewAmount('x', '1')).toBe('')
    expect(previewAmount('1', '')).toBe('')
    expect(previewAmount('-1', '1')).toBe('')
  })
})

describe('currency hint', () => {
  const rates = { items: [
    { from_ccy: 'USD', to_ccy: 'CNY', rate: '7.10000000', effective_from: at(-86400_000), status: 'published' },
    { from_ccy: 'USD', to_ccy: 'CNY', rate: '7.20000000', effective_from: at(-3600_000), status: 'published' },
    { from_ccy: 'USD', to_ccy: 'CNY', rate: '9.00000000', effective_from: at(3600_000), status: 'published' },
  ] }

  it('picks the newest rate already in force', () => {
    expect(latestRate(rates, 'usd', NOW).rate).toBe('7.20000000')
    expect(latestRate(rates, 'EUR', NOW)).toBeNull()
  })

  it('is silent for CNY and warns about no conversion for anything else', () => {
    expect(currencyNote('CNY', rates, NOW)).toBeNull()
    expect(currencyNote('', rates, NOW)).toBeNull()
    const usd = currencyNote('USD', rates, NOW)
    expect(usd.warn).toBe(true)
    expect(usd.text).toContain('不做换汇')
    expect(usd.text).toContain('1 USD = 7.2 CNY')
    expect(currencyNote('EUR', rates, NOW).text).toContain('没有 EUR → CNY')
  })
})

describe('price overview rows', () => {
  const labels = { gb_month: 'GB·月', million_tokens: '百万 tokens', image: '张' }
  const unitLabel = (c) => labels[c] || c || ''

  it('separates product prices from model prices and shows units', () => {
    const rows = priceOverviewRows([
      { id: 1, public_model: 'sto-1', sku_code: 'sto-1', currency: 'CNY', unit_price: '10.00000000', version: 2, effective_from: at(-1000) },
      { id: 2, public_model: 'demo-gpu', currency: 'CNY', input_price: '0.00200000', output_price: '0.00800000', version: 1, effective_from: at(-1000) },
      { id: 3, public_model: 'img-model', currency: 'CNY', unit_price: '0.5', bill_unit: 'image', version: 1, effective_from: at(-1000) },
    ], { 'sto-1': { name: 'Disk', bill_unit: 'gb_month' } }, unitLabel)
    expect(rows.map((r) => r.kind)).toEqual(['sku', 'model', 'model'])
    expect(rows[0]).toMatchObject({ title: 'Disk', code: 'sto-1', priceText: '10', unit: 'GB·月', version: 2 })
    expect(rows[1]).toMatchObject({ title: 'demo-gpu', priceText: '输入 0.002 · 输出 0.008', unit: '百万 tokens' })
    expect(rows[2]).toMatchObject({ priceText: '0.5', unit: '张' })
  })

  it('copes with a missing name map and empty input', () => {
    expect(priceOverviewRows(undefined)).toEqual([])
    const [row] = priceOverviewRows([{ id: 1, sku_code: 'x', public_model: 'x', currency: 'CNY', unit_price: '1', version: 1 }])
    expect(row.title).toBe('x')
    expect(row.from).toBe('')
  })
})
