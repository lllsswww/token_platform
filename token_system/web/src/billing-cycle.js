export const INVOICE_CYCLES = [
  { value: 'daily', label: '按日', hint: '每个自然日出具一张账单。后台会出已经结束的上一天。' },
  { value: 'weekly', label: '按周', hint: '周一至周日为一期。后台会出上一完整周。' },
  { value: 'monthly', label: '按月', hint: '按自然月出账。后台会出上一完整月。' },
  { value: 'quarterly', label: '按季', hint: '按自然季度出账（1–3 / 4–6 / 7–9 / 10–12 月）。' },
  { value: 'yearly', label: '按年', hint: '按自然年出账。后台会出上一个完整年。' },
]

export const METERING_WINDOWS = [
  { value: 'hourly', label: '按小时汇总', hint: '用量写入小时桶，给报表和对账用，不会每小时出一张账单。' },
  { value: 'minutely', label: '按分钟汇总', hint: '更细的内部汇总粒度。仍然按日出账周期出账单，不会每分钟一张 billing_record。' },
]

export const BILLING_CYCLES = INVOICE_CYCLES

const ALL_CYCLE_META = [
  ...INVOICE_CYCLES,
  ...METERING_WINDOWS,
  { value: 'hourly', label: '按时（历史账单）', hint: '旧数据：曾按小时出账，现已改为计量窗口。' },
  { value: 'minutely', label: '按分（历史账单）', hint: '旧数据：曾按分钟出账，现已改为计量窗口。' },
]

export function cycleMeta(code) {
  const value = String(code || 'monthly').toLowerCase()
  return ALL_CYCLE_META.find((c) => c.value === value) || INVOICE_CYCLES.find((c) => c.value === 'monthly')
}

export function cycleLabel(code) {
  return cycleMeta(code).label
}

export function cycleHint(code) {
  return cycleMeta(code).hint
}

export function windowMeta(code) {
  const value = String(code || 'hourly').toLowerCase()
  return METERING_WINDOWS.find((c) => c.value === value) || METERING_WINDOWS[0]
}

export function windowLabel(code) {
  return windowMeta(code).label
}

export function windowHint(code) {
  return windowMeta(code).hint
}

function pad(n) {
  return String(n).padStart(2, '0')
}

function isoWeek(d) {
  const date = new Date(Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()))
  const day = date.getUTCDay() || 7
  date.setUTCDate(date.getUTCDate() + 4 - day)
  const yearStart = new Date(Date.UTC(date.getUTCFullYear(), 0, 1))
  const week = Math.ceil((((date - yearStart) / 86400000) + 1) / 7)
  return `${date.getUTCFullYear()}-W${pad(week)}`
}

export function defaultPeriod(cycle, now = new Date()) {
  const d = new Date(now.getTime())
  switch (cycleMeta(cycle).value) {
    case 'minutely':
      d.setSeconds(0, 0)
      d.setMinutes(d.getMinutes() - 1)
      return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
    case 'hourly':
      d.setMinutes(0, 0, 0)
      d.setHours(d.getHours() - 1)
      return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:00`
    case 'daily':
      d.setDate(d.getDate() - 1)
      return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
    case 'weekly': {
      const day = d.getDay() || 7
      d.setDate(d.getDate() - (day - 1) - 7)
      return isoWeek(d)
    }
    case 'quarterly': {
      let y = d.getFullYear()
      let q = Math.floor(d.getMonth() / 3)
      q -= 1
      if (q < 0) {
        q = 3
        y -= 1
      }
      return `${y}-Q${q + 1}`
    }
    case 'yearly':
      return String(d.getFullYear() - 1)
    default:
      d.setDate(1)
      d.setMonth(d.getMonth() - 1)
      return `${d.getFullYear()}-${pad(d.getMonth() + 1)}`
  }
}

export function quarterOptions(now = new Date()) {
  const out = []
  let y = now.getFullYear()
  let q = Math.floor(now.getMonth() / 3) + 1
  q -= 1
  if (q === 0) {
    q = 4
    y -= 1
  }
  for (let i = 0; i < 8; i += 1) {
    out.push({ value: `${y}-Q${q}`, label: `${y} 年 Q${q}` })
    q -= 1
    if (q === 0) {
      q = 4
      y -= 1
    }
  }
  return out
}
