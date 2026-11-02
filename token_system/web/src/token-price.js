// Stored price_plan.input/output_price is 元 / 1K tokens (Freeze/Charge TokenUnit=1000).
// Selling UI lists 元 / 百万 tokens.
export const TOKEN_LIST_SCALE = 1000

export function toMillionPrice(stored) {
  const n = Number(stored)
  if (!Number.isFinite(n)) return ''
  return trimZeros((n * TOKEN_LIST_SCALE).toFixed(6))
}

export function millionPriceLabel(stored) {
  if (stored === null || stored === undefined || String(stored).trim() === '') return ''
  const listed = toMillionPrice(stored)
  if (listed === '') return ''
  return `${listed} 元/百万`
}

export function fromMillionPrice(listed) {
  const n = Number(String(listed || '').trim())
  if (!Number.isFinite(n) || n < 0) return '0'
  return (n / TOKEN_LIST_SCALE).toFixed(8)
}

function trimZeros(s) {
  if (!s.includes('.')) return s
  return s.replace(/\.?0+$/, '') || '0'
}

// meter price on price_plan.rules. Token meters are stored as 元 / 1K, same as input_price.
// tool_call is 元 / 次 and is returned as entered.
export function meterListed(rules, name) {
  let doc = rules
  if (typeof rules === 'string') {
    try { doc = JSON.parse(rules) } catch { return '' }
  }
  if (!doc || typeof doc !== 'object') return ''
  const raw = doc.meters?.[name]?.price
  if (raw === undefined || raw === null || String(raw).trim() === '') return ''
  if (name === 'tool_call') {
    const n = Number(raw)
    return Number.isFinite(n) ? trimZeros(n.toFixed(8)) : ''
  }
  return toMillionPrice(raw)
}
