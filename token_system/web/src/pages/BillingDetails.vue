<template>
  <section class="card">
    <form class="filter-board" @submit.prevent="query">
      <label>
        统计口径
        <select v-model="grain">
          <option value="day">按天（本地自然日）</option>
        </select>
      </label>
      <label>
        开始
        <input v-model="from" type="date" required />
      </label>
      <label>
        结束
        <input v-model="to" type="date" required />
      </label>
      <label>
        产品
        <input v-model="product" placeholder="模型名称，可空" />
      </label>
      <label>
        计费项
        <select v-model="meter">
          <option value="all">全部</option>
          <option value="input">输入</option>
          <option value="output">输出</option>
        </select>
      </label>
      <div class="filter-actions">
        <button class="btn" type="submit" :disabled="loading">查询</button>
        <button class="btn secondary" type="button" :disabled="!queried || !rows.length" @click="exportCsv">导出</button>
        <router-link class="usage-link" to="/ledger">查看变动记录</router-link>
      </div>
    </form>

    <p v-if="error" class="alert err">{{ error }}</p>

    <p v-if="queried" class="lead tight">
      账单金额 ¥{{ money(bill) }} = 计费金额 ¥{{ money(gross) }} − 折扣优惠金额 ¥{{ money(discount) }} − 代金券抵扣金额 ¥{{ money(gift) }}
    </p>
    <p v-if="queried" class="muted tiny">查询范围是开始日 00:00 到结束日 24:00（本地时间）。代金券抵扣来自赠送余额，账单金额来自账户余额。金额来自已有批价和流水，本页不重新计价。</p>
    <p v-if="notice" class="muted tiny">{{ notice }}</p>

    <div class="asset-tabs" role="tablist">
      <button type="button" :class="{ on: view === 'detail' }" @click="view = 'detail'">明细</button>
      <button type="button" :class="{ on: view === 'minute' }" @click="view = 'minute'">分钟级</button>
      <button type="button" :class="{ on: view === 'key' }" @click="view = 'key'">按密钥</button>
      <button type="button" :class="{ on: view === 'model' }" @click="view = 'model'">模型任务视图</button>
    </div>

    <div v-if="!queried" class="empty-art">
      <svg viewBox="0 0 120 80" aria-hidden="true"><rect x="28" y="22" width="64" height="40" rx="6" fill="#efeaff"/><path d="M40 42h40M40 50h24" stroke="#6d4aff" stroke-width="3" stroke-linecap="round"/></svg>
      <p>请选择明细维度进行查询</p>
    </div>
    <div v-else class="table-wrap">
      <table>
        <thead>
          <tr>
            <th v-if="view === 'minute'">时间</th>
            <th>API Key</th>
            <th>API Key 描述</th>
            <th>模型名称</th>
            <th class="num">原始用量</th>
            <th class="num">抵扣用量</th>
            <th>用量单位</th>
            <th class="num">折扣优惠金额</th>
            <th class="num">代金券抵扣金额</th>
            <th class="num">账单金额</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!shown.length">
            <td v-if="!shown.length" :colspan="view === 'minute' ? 10 : 9" class="muted">这段时间没有用量。</td>
          </tr>
          <tr v-for="row in shown" :key="row.key">
            <td v-if="view === 'minute'">{{ row.minute }}</td>
            <td class="mono tiny">{{ row.keyMask }}</td>
            <td>{{ row.keyName }}</td>
            <td class="mono tiny">{{ row.model }}</td>
            <td class="num">{{ row.usage }}</td>
            <td class="num">{{ offsetText(row) }}</td>
            <td>tokens</td>
            <td class="num">{{ money(row.discount) }}</td>
            <td class="num">{{ money(row.gift) }}</td>
            <td class="num">{{ money(row.bill) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { computed, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'

const today = new Date().toISOString().slice(0, 10)
const from = ref(today)
const to = ref(today)
const product = ref('')
const meter = ref('all')
const grain = ref('day')
const view = ref('detail')
const loading = ref(false)
const queried = ref(false)
const notice = ref('')
const error = ref('')
const rows = ref([])
const gross = ref(0)
const gift = ref(0)
const discount = ref(0)
const bill = ref(0)

const shown = computed(() => {
  if (view.value === 'detail') return rows.value
  const groups = new Map()
  for (const row of rows.value) {
    const key = view.value === 'minute' ? `${row.minute}|${row.model}` : view.value === 'key' ? row.keyMask : row.model
    const prev = groups.get(key) || { ...row, key, usage: 0, offsetUsage: 0, offsetUnknown: false, discount: 0, gift: 0, bill: 0 }
    prev.usage += row.usage
    if (row.offsetUsage == null) prev.offsetUnknown = true
    else prev.offsetUsage += row.offsetUsage
    prev.discount += row.discount
    prev.gift += row.gift
    prev.bill += row.bill
    if (view.value === 'model') prev.keyMask = '—'
    if (view.value !== 'detail' && view.value !== 'minute') prev.model = view.value === 'model' ? row.model : '多个'
    groups.set(key, prev)
  }
  return [...groups.values()]
})

function money(v) {
  const n = Number(v) || 0
  return n.toFixed(2)
}

function offsetText(row) {
  if (row.offsetUsage == null || row.offsetUnknown) return '—'
  return row.offsetUsage
}

function localMinute(iso) {
  const when = new Date(iso)
  if (Number.isNaN(when.getTime())) return ''
  const pad = (n) => String(n).padStart(2, '0')
  return `${when.getFullYear()}-${pad(when.getMonth() + 1)}-${pad(when.getDate())} ${pad(when.getHours())}:${pad(when.getMinutes())}`
}

async function fetchPages(load, limit) {
  const items = []
  let page = 1
  let total = Infinity
  while (items.length < total && page <= limit) {
    const data = await load(page)
    const batch = data.items || []
    total = Number(data.total ?? items.length + batch.length)
    items.push(...batch)
    if (!batch.length) break
    page += 1
  }
  return { items, truncated: items.length < total }
}

function dayStart(value) {
  return new Date(`${value}T00:00:00`)
}

function usageOf(item) {
  if (meter.value === 'input') return Number(item.prompt_tokens) || 0
  if (meter.value === 'output') return Number(item.completion_tokens) || 0
  return Number(item.total_tokens) || Number(item.prompt_tokens || 0) + Number(item.completion_tokens || 0)
}

function ratingDiscount(item) {
  let raw = item?.rating_detail
  if (!raw) return 0
  if (typeof raw === 'string') {
    try { raw = JSON.parse(raw) } catch { return 0 }
  }
  const discount = Number(raw.discount_amount)
  if (!Number.isFinite(discount) || discount <= 0) return 0
  return discount
}

function ledgerKey(requestID) {
  return String(requestID || '').replace(/^(compute|storage|network|token):/, '')
}

async function query() {
  loading.value = true
  error.value = ''
  notice.value = ''
  queried.value = true
  try {
    const start = dayStart(from.value)
    const end = dayStart(to.value)
    end.setDate(end.getDate() + 1)
    const model = product.value.trim()
    const usage = await fetchPages((page) => {
      const q = new URLSearchParams()
      q.set('page', String(page))
      q.set('page_size', '100')
      q.set('from', start.toISOString())
      q.set('to', end.toISOString())
      if (model) q.set('model', model)
      return api.listUsage(q.toString())
    }, 20)
    const want = new Set((usage.items || []).map((item) => item.request_id).filter(Boolean))
    let ledger = []
    let ledgerShort = false
    if (!hasCap('ledger.read')) {
      notice.value = '当前账号不能查看流水，金额列留空。'
    } else if (want.size) {
      const found = []
      let page = 1
      let total = Infinity
      while (page <= 30 && (page - 1) * 100 < total) {
        const data = await api.listLedger(`page=${page}&page_size=100`)
        const batch = data.items || []
        total = Number(data.total || 0)
        if (!batch.length) break
        let older = 0
        for (const item of batch) {
          if (want.has(item.request_id) || want.has(ledgerKey(item.request_id))) found.push(item)
          const at = new Date(item.created_at).getTime()
          if (Number.isFinite(at) && at < start.getTime()) older += 1
        }
        const pending = [...want].some((id) => !found.some((row) => row.request_id === id || ledgerKey(row.request_id) === id))
        if (!pending) break
        if (older === batch.length) {
          ledgerShort = true
          break
        }
        page += 1
        if (page > 30) ledgerShort = true
      }
      ledger = found
      if ([...want].some((id) => !found.some((row) => row.request_id === id || ledgerKey(row.request_id) === id))) ledgerShort = true
    }
    const notes = []
    if (usage.truncated) notes.push('用量超过 2000 条，后面的没有计入。')
    if (ledgerShort) notes.push('部分请求没有对上这段时间里的流水，金额可能偏少。')
    if (notes.length) notice.value = [notice.value, ...notes].filter(Boolean).join('')
    const byRequest = new Map()
    for (const item of ledger) {
      const id = ledgerKey(item.request_id)
      if (!id) continue
      const bucket = byRequest.get(id) || { gift: 0, cash: 0, discount: 0, priced: false }
      const amount = Math.abs(Number(item.amount) || 0)
      if (item.type === 'GIFT_CHARGE') bucket.gift += amount
      else if (item.type === 'CHARGE') bucket.cash += amount
      if (!bucket.priced) {
        const off = ratingDiscount(item)
        if (off > 0 || item.rating_detail) {
          bucket.discount = off
          bucket.priced = true
        }
      }
      byRequest.set(id, bucket)
    }
    const names = new Map()
    if (hasCap('token.read')) {
      try {
        const tokens = await api.listTokens('all')
        for (const token of tokens.items || []) names.set(token.token_prefix, token.name || '')
      } catch {
        /* description stays empty */
      }
    }
    let g = 0
    let cash = 0
    let off = 0
    rows.value = (usage.items || []).map((item) => {
      const moneyRow = byRequest.get(item.request_id) || { gift: 0, cash: 0, discount: 0 }
      g += moneyRow.gift
      cash += moneyRow.cash
      off += moneyRow.discount
      const prefix = item.token_prefix || ''
      return {
        key: item.request_id,
        keyMask: prefix ? `sk-${prefix}…` : '—',
        keyName: names.get(prefix) || '—',
        model: item.model || item.sku_code || '—',
        minute: localMinute(item.created_at),
        usage: usageOf(item),
        offsetUsage: moneyRow.gift ? null : 0,
        discount: moneyRow.discount,
        gift: moneyRow.gift,
        bill: moneyRow.cash,
      }
    })
    gift.value = g
    discount.value = off
    gross.value = cash + g + off
    bill.value = cash
  } catch (e) {
    error.value = e.message
    rows.value = []
  } finally {
    loading.value = false
  }
}

function exportCsv() {
  const head = ['时间', 'API Key', '描述', '模型', '原始用量', '抵扣用量', '折扣', '代金券', '账单金额']
  const lines = shown.value.map((row) => [row.minute || '', row.keyMask, row.keyName, row.model, row.usage, offsetText(row), money(row.discount), money(row.gift), money(row.bill)].join(','))
  const blob = new Blob([`\uFEFF${head.join(',')}\n${lines.join('\n')}`], { type: 'text/csv;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `billing-${from.value}-${to.value}.csv`
  a.click()
  URL.revokeObjectURL(url)
}
</script>
