// Pure helpers for the SKU pricing panel (SkuPricing.vue) and the price
// overview page. Nothing here touches the network or the DOM.
import { billUnitLabel } from './bill-unit'

// ---- price status of a SKU (the `price_status` field of GET /catalog/skus) ----

export const PRICE_STATUS = {
  published: { label: '已发布', tone: 'tone-available' },
  scheduled: { label: '即将生效', tone: 'warn' },
  expired: { label: '已过期', tone: 'off' },
  unpublished: { label: '未发布', tone: 'warn' },
}

export const PRICE_STATUS_ORDER = ['published', 'scheduled', 'expired', 'unpublished']

export function priceStatusLabel(status) {
  return PRICE_STATUS[status]?.label || '未发布'
}

export function priceStatusTone(status) {
  return PRICE_STATUS[status]?.tone || 'warn'
}

// `price_status` comes from the server. Older responses did not have it: fall
// back to whether a published price is attached.
export function priceStatusOf(item) {
  if (item?.price_status && PRICE_STATUS[item.price_status]) return item.price_status
  return item?.price?.has_published ? 'published' : 'unpublished'
}

// ---- versions of one SKU (rows of GET /price-plans) ----

export const PHASE_LABEL = {
  draft: '草稿',
  current: '生效中',
  scheduled: '即将生效',
  superseded: '已被新版本取代',
  ended: '已过有效期',
  retired: '已下线',
}

export const PHASE_TONE = {
  draft: '',
  current: 'tone-available',
  scheduled: 'warn',
  superseded: 'off',
  ended: 'off',
  retired: 'off',
}

// Platform-level versions only. A tenant-specific price (tenant_id > 0) is a
// separate thing that this panel does not edit.
export function platformPlans(res) {
  const items = Array.isArray(res) ? res : res?.items || []
  return items.filter((p) => !(Number(p.tenant_id) > 0))
}

function timeOf(p) {
  const t = p.effective_from ? Date.parse(p.effective_from) : NaN
  return Number.isNaN(t) ? null : t
}

// effective_to is exclusive, the same as the server: at that instant the price is gone.
function endOf(p) {
  const t = p.effective_to ? Date.parse(p.effective_to) : NaN
  return Number.isNaN(t) ? null : t
}

function ended(p, now) {
  const end = endOf(p)
  return end != null && end <= now
}

function newer(a, b) {
  const ta = timeOf(a)
  const tb = timeOf(b)
  if (ta !== tb) return ta > tb
  return a.version > b.version
}

// Same pick as the server (CurrentSKUPrices / latestList): among published
// versions whose effective_from has passed and whose effective_to (if any) has
// not, the latest effective_from wins, then the highest version.
export function currentPlan(plans, now = Date.now()) {
  let best = null
  for (const p of plans) {
    if (p.status !== 'published') continue
    const t = timeOf(p)
    if (t == null || t > now || ended(p, now)) continue
    if (!best || newer(p, best)) best = p
  }
  return best
}

// Adds `phase` to every version and sorts newest version first.
export function annotatePlans(plans, now = Date.now()) {
  const cur = currentPlan(plans, now)
  return [...plans]
    .map((p) => {
      let phase
      if (p.status === 'draft') phase = 'draft'
      else if (p.status === 'retired') phase = 'retired'
      else if (cur && p.id === cur.id) phase = 'current'
      else if (ended(p, now)) phase = 'ended'
      else {
        const t = timeOf(p)
        phase = t != null && t > now ? 'scheduled' : 'superseded'
      }
      return { ...p, phase }
    })
    .sort((a, b) => b.version - a.version || b.id - a.id)
}

// What the customer is charged if `plan` goes offline: the next published
// version in force, or nothing.
export function fallbackAfterRetire(plans, plan, now = Date.now()) {
  return currentPlan(plans.filter((p) => p.id !== plan.id), now)
}

// ---- price overview rows (GET /price-plans/effective) ----

function isPositive(v) {
  return Number(v) > 0
}

// One display row per effective price. A plan with a `sku_code` is a product
// price; the rest are model prices. `skuMap` is `{sku_code: sku}` (optional) and
// supplies names and units; `unitLabel` maps a unit code to its Chinese label.
export function priceOverviewRows(plans, skuMap = {}, unitLabel = (c) => c) {
  return (plans || []).map((p) => {
    const isSku = !!String(p.sku_code || '').trim()
    const code = isSku ? p.sku_code : p.public_model
    const sku = isSku ? skuMap[p.sku_code] : null
    let priceText
    let unit
    if (isSku) {
      priceText = trimZeros(p.unit_price) || '—'
      unit = unitLabel(sku?.bill_unit || p.bill_unit) || ''
    } else if (isPositive(p.unit_price) && p.bill_unit) {
      priceText = trimZeros(p.unit_price)
      unit = unitLabel(p.bill_unit)
    } else {
      priceText = `输入 ${trimZeros(p.input_price) || '0'} · 输出 ${trimZeros(p.output_price) || '0'}`
      unit = '百万 tokens'
    }
    const t = Date.parse(p.effective_from)
    const end = Date.parse(p.effective_to)
    return {
      id: p.id,
      kind: isSku ? 'sku' : 'model',
      code,
      title: sku?.name || code,
      currency: p.currency || 'CNY',
      priceText,
      unit,
      version: p.version,
      from: Number.isNaN(t) ? '' : new Date(t).toLocaleString('zh-CN', { hour12: false }),
      to: Number.isNaN(end) ? '' : new Date(end).toLocaleString('zh-CN', { hour12: false }),
    }
  })
}

// ---- the draft form ----

export const MEDIA_UNITS = ['image', 'video_second', 'chars_10k']

export function emptyPriceForm() {
  return { id: 0, unit_price: '', currency: 'CNY', effective_from: '', effective_to: '' }
}

export function formFromPlan(plan) {
  return {
    id: plan.id,
    unit_price: trimZeros(plan.unit_price || ''),
    currency: plan.currency || 'CNY',
    effective_from: '',
    effective_to: '',
  }
}

export function trimZeros(s) {
  const v = String(s ?? '').trim()
  if (!v.includes('.')) return v
  return v.replace(/0+$/, '').replace(/\.$/, '')
}

const MONEY_RE = /^\d+(\.\d{1,8})?$/

export function validatePriceForm(form, now = Date.now()) {
  const price = String(form.unit_price ?? '').trim()
  if (!price) return '请填写单价'
  if (!MONEY_RE.test(price)) return '单价需为数字，最多 8 位小数'
  if (!(Number(price) > 0)) return '单价必须大于 0。包月商品填 0 会免费卖出'
  if (!/^[A-Za-z]{3}$/.test(String(form.currency || '').trim())) return '币种需为 3 位字母，例如 CNY'
  if (form.effective_from && Number.isNaN(Date.parse(form.effective_from))) return '生效时间格式不对'
  if (form.effective_to) {
    const end = Date.parse(form.effective_to)
    if (Number.isNaN(end)) return '失效时间格式不对'
    const start = form.effective_from ? Date.parse(form.effective_from) : now
    if (end <= start) return '失效时间必须晚于生效时间'
    if (end <= now) return '失效时间必须晚于现在'
  }
  return ''
}

// Body for POST/PUT /price-plans. `publicModel` is the key the SKU's earlier
// versions use (the version counter is per public_model); it defaults to the
// SKU code, which is what the seed data does.
export function buildPriceBody(sku, form, publicModel) {
  const body = {
    public_model: publicModel || sku.sku_code,
    sku_code: sku.sku_code,
    currency: String(form.currency || 'CNY').trim().toUpperCase(),
    input_price: '0',
    output_price: '0',
    unit_price: String(form.unit_price).trim(),
  }
  if (MEDIA_UNITS.includes(sku.bill_unit)) body.bill_unit = sku.bill_unit
  return body
}

// `<input type="datetime-local">` value -> RFC3339 for the publish request.
export function effectiveFromBody(local) {
  if (!local) return {}
  const t = Date.parse(local)
  if (Number.isNaN(t)) return {}
  return { effective_from: new Date(t).toISOString() }
}

// Same for the optional end of the validity window.
export function effectiveToBody(local) {
  if (!local) return {}
  const t = Date.parse(local)
  if (Number.isNaN(t)) return {}
  return { effective_to: new Date(t).toISOString() }
}

// Body of the publish request: start (empty = now) and optional end.
export function publishBody(form) {
  return { ...effectiveFromBody(form?.effective_from), ...effectiveToBody(form?.effective_to) }
}

// ---- quote preview (client side: unit price x quantity) ----

const SCALE = 8

function toScaled(v) {
  const s = String(v ?? '').trim()
  if (!/^\d+(\.\d+)?$/.test(s)) return null
  const [i, f = ''] = s.split('.')
  return BigInt(i + f.slice(0, SCALE).padEnd(SCALE, '0'))
}

// unit x qty with exact decimal arithmetic, rounded half up to 8 places and
// trimmed. Returns '' when either side is not a non-negative decimal.
export function previewAmount(unit, qty) {
  const a = toScaled(unit)
  const b = toScaled(qty)
  if (a == null || b == null) return ''
  const unitScale = 10n ** BigInt(SCALE)
  let prod = a * b // scale 16
  prod = (prod + unitScale / 2n) / unitScale // back to scale 8, half up
  const digits = prod.toString().padStart(SCALE + 1, '0')
  const whole = digits.slice(0, -SCALE)
  const frac = digits.slice(-SCALE)
  return trimZeros(`${whole}.${frac}`)
}

export function unitLabelOf(sku) {
  return billUnitLabel(sku?.bill_unit)
}

// ---- currency / exchange rate hint ----

export const SETTLEMENT_CCY = 'CNY'

// Newest published rate `currency -> CNY` that is already in force, or null.
export function latestRate(rates, currency, now = Date.now()) {
  const items = Array.isArray(rates) ? rates : rates?.items || []
  const from = String(currency || '').toUpperCase()
  let best = null
  for (const r of items) {
    if (String(r.from_ccy || '').toUpperCase() !== from) continue
    if (String(r.to_ccy || '').toUpperCase() !== SETTLEMENT_CCY) continue
    if (r.status && r.status !== 'published') continue
    const t = Date.parse(r.effective_from)
    if (Number.isNaN(t) || t > now) continue
    if (!best || t > Date.parse(best.effective_from)) best = r
  }
  return best
}

// One line for the form. Orders take the unit price as it is and do not
// convert currencies (catalog.CheckoutUnit), so a non-CNY price is a warning,
// not just information.
export function currencyNote(currency, rates, now = Date.now()) {
  const cur = String(currency || '').trim().toUpperCase()
  if (!cur || cur === SETTLEMENT_CCY) return null
  const rate = latestRate(rates, cur, now)
  const rateText = rate
    ? `最近汇率 1 ${cur} = ${trimZeros(rate.rate)} ${SETTLEMENT_CCY}（${String(rate.effective_from).slice(0, 10)} 起）。`
    : `汇率表里没有 ${cur} → ${SETTLEMENT_CCY} 的已生效汇率。`
  return {
    warn: true,
    text: `商品下单不做换汇：订单直接使用这个单价数字，不会按汇率折算。${rateText}不是 ${SETTLEMENT_CCY} 的价格请先确认订单币种。`,
    rate,
  }
}
