// Pure helpers of the catalog screens (console shelf management and portal
// shop). Nothing here touches the session, the router or the API, so the
// same functions serve ConsoleCatalog, PortalShop and the shared components.
import { billUnitLabel } from './bill-unit'
import { toMillionPrice } from './token-price'

export const SKU_TYPES = ['compute', 'storage', 'network']

export function normalizeView(v) {
  const raw = Array.isArray(v) ? v[0] : v
  if (raw === 'compose') return 'compose'
  if (raw === 'sku' || raw === 'single') return 'sku'
  if (raw === 'bundle' || raw === 'bundles' || raw === 'combo') return 'bundle'
  if (raw === 'compute' || raw === 'gpu') return 'compute'
  if (raw === 'storage') return 'storage'
  if (raw === 'network') return 'network'
  return 'all'
}

export function typeLabel(t) {
  return { token: 'Token', compute: 'GPU', storage: '存储', network: '网络' }[t] || t || '商品'
}

export function billLabel(t) {
  return t === 'subscription' ? '包月' : '按量'
}

export function audienceLabel(a) {
  if (a === 'enterprise') return '只卖给企业'
  if (a === 'personal') return '只卖给个人'
  return ''
}

export function durationText(item) {
  return item.duration_months ? `可用 ${item.duration_months} 个月` : '不限使用时长'
}

export function bundleSubtitle(item) {
  const bits = []
  if (item.scenario_summary) bits.push(item.scenario_summary)
  bits.push(durationText(item))
  return bits.join(' · ')
}

export function canAdjustBundle(item) {
  const rows = item?.items || []
  if (rows.length !== 3) return false
  const types = new Set(rows.map((it) => it.resource_type))
  return types.size === 3 && types.has('compute') && types.has('storage') && types.has('network')
}

export function outsideSaleWindow(item) {
  const now = Date.now()
  const from = item.effective_from ? Date.parse(item.effective_from) : NaN
  const to = item.effective_to ? Date.parse(item.effective_to) : NaN
  if (Number.isFinite(from) && from > now) return true
  if (Number.isFinite(to) && to < now) return true
  return false
}

export function specOf(item) {
  const s = item?.spec
  if (!s || typeof s !== 'object' || Array.isArray(s)) return {}
  return s
}

export function composeSpecLine(item) {
  const spec = specOf(item)
  if (item.resource_type === 'compute') {
    const pool = spec.pool_id ? `资源池 #${spec.pool_id}` : '未关联资源池'
    const model = spec.model || spec.public_model || '未关联模型'
    return `${spec.gpu_type || '卡型未标'} × ${spec.gpu_count || 1} · ${pool} · 模型 ${model}`
  }
  if (item.resource_type === 'storage') return `容量 ${spec.capacity_gb || '—'} GB`
  return `带宽 ${spec.bandwidth_mbps || '—'} Mbps`
}

export function qtySuffix(q) {
  const n = Number(q)
  if (!Number.isFinite(n) || n === 1) return ''
  return ` × ${n}`
}

export function formatMoney(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return '—'
  if (n === 0) return '0.00'
  if (n >= 1) return n.toFixed(2)
  return n.toFixed(4)
}

export function priceText(item) {
  const p = item.price || {}
  if (!p.has_published) return '待发布'
  if (item.billing_mode === 'metered' && Number(p.unit_price || 0) > 0) return formatMoney(p.unit_price)
  if (item.resource_type === 'token') return `${toMillionPrice(p.input_price)} / ${toMillionPrice(p.output_price)}`
  if (Number(p.unit_price || 0) > 0) return formatMoney(p.unit_price)
  return '按量计费'
}

export function priceUnit(item) {
  if (!item.price?.has_published) return ''
  const label = item.bill_unit_label || billUnitLabel(item.bill_unit)
  return label ? `/ ${label}` : ''
}

export function invPct(item) {
  const cap = item.inventory?.capacity || 0
  if (!cap) return 0
  return Math.max(4, Math.round((item.inventory.available / cap) * 100))
}

// skuByCode: (code) => sku | undefined
export function bundleQuote(bundle, skuByCode) {
  let opening = 0
  let currency = 'CNY'
  let metered = 0
  let unpublished = 0
  let priced = 0
  for (const it of bundle.items || []) {
    const sku = skuByCode(it.sku_code)
    if (!sku?.price?.has_published) {
      unpublished += 1
      continue
    }
    currency = sku.price.currency || currency
    const qty = Number(it.quantity || 1) || 1
    if (sku.billing_mode === 'metered') {
      metered += 1
      continue
    }
    priced += 1
    opening += Number(sku.price.unit_price || 0) * qty
  }
  return {
    opening,
    currency,
    metered,
    unpublished,
    priced,
    showOpening: priced > 0 && opening > 0,
  }
}

export function bundlePriceHint(quote) {
  if (quote.unpublished) return '有商品还没发布价格。创建订单前会按生效价算出应付。'
  if (quote.metered && quote.showOpening) return '按量商品这次不收费，用了再扣。'
  if (quote.metered) return '这套按用量计费，开通时不收费。'
  return '这是已发布价格加总的开通参考，以确认订单时的金额为准。'
}
