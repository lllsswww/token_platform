export const BILL_UNITS = [
  { value: 'million_tokens', label: '百万 tokens', hint: '对话 / 补全按 token 计量，定价按百万 tokens 展示。' },
  { value: 'gpu_second', label: 'GPU·秒', hint: '按占用秒数 × 卡数。' },
  { value: 'month', label: '月', hint: '包月规格，到期再出下一期。' },
  { value: 'gb', label: 'GB', hint: '按存储容量计量。' },
  { value: 'gb_month', label: 'GB·月', hint: '包月存储容量。' },
  { value: 'mbps', label: 'Mbps', hint: '按带宽规格。' },
  { value: 'request', label: '次', hint: '按调用次数。' },
  { value: 'image', label: '张', hint: '按生成图片张数。' },
  { value: 'video_second', label: '秒', hint: '按视频时长。' },
  { value: 'chars_10k', label: '万字符', hint: '按处理字符数（每 1 万）。' },
]

export const RESOURCE_BILL_UNITS = BILL_UNITS.filter((u) => u.value !== 'million_tokens')

export function defaultBillUnit(resourceType, billingMode) {
  if (resourceType === 'token') return 'million_tokens'
  if (resourceType === 'compute') return billingMode === 'subscription' ? 'month' : 'gpu_second'
  if (resourceType === 'storage') return billingMode === 'subscription' ? 'gb_month' : 'gb'
  if (resourceType === 'network') return billingMode === 'subscription' ? 'month' : 'mbps'
  return 'request'
}

export function billUnitMeta(code) {
  const value = String(code || '').toLowerCase()
  return BILL_UNITS.find((u) => u.value === value) || null
}

export function billUnitLabel(code) {
  return billUnitMeta(code)?.label || code || ''
}

export function billUnitPath(code) {
  const label = billUnitLabel(code)
  return label ? `/ ${label}` : ''
}
