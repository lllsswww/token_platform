export const PSP_OPTIONS = [
  {
    value: 'wechat',
    label: '微信支付',
    icon: 'wechat',
    hint: '沙箱',
    search: 'wechat weixin 微信 支付 wx',
  },
  {
    value: 'alipay',
    label: '支付宝',
    icon: 'alipay',
    hint: '沙箱',
    search: 'alipay 支付宝 zfb',
  },
  {
    value: 'manual',
    label: '人工确认',
    icon: 'manual',
    hint: '内网对账',
    search: 'manual 人工 对账 确认',
  },
]

const byCode = new Map(PSP_OPTIONS.map((p) => [p.value, p]))

export function pspMeta(code) {
  const key = String(code || '').trim().toLowerCase()
  return byCode.get(key) || { value: key, label: key || '—', icon: key, hint: '', search: key }
}

export function pspLabel(code) {
  if (!code) return '—'
  return pspMeta(code).label
}
