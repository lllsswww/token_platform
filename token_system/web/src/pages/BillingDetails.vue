<template>
  <div class="bill-hub">
    <div class="asset-tabs bill-sections" role="tablist">
      <button v-if="canUsage" type="button" :class="{ on: section === 'usage' }" @click="openSection('usage')">用量</button>
      <button v-if="canOrders" type="button" :class="{ on: section === 'orders' }" @click="openSection('orders')">订单</button>
      <button v-if="canInvoices" type="button" :class="{ on: section === 'invoices' }" @click="openSection('invoices')">发票</button>
    </div>
    <p v-if="sectionNote" class="muted tiny bill-section-note">{{ sectionNote }}</p>

    <section v-if="section === 'usage'" class="bill-usage">
      <form class="bill-toolbar" @submit.prevent="query">
        <select v-model="grain" aria-label="统计口径">
          <option value="day">按天</option>
        </select>
        <div class="bill-range">
          <input v-model="from" type="date" required aria-label="开始日期" />
          <span class="bill-range-sep" aria-hidden="true">—</span>
          <input v-model="to" type="date" required aria-label="结束日期" />
        </div>
        <input v-model="product" class="bill-product" placeholder="模型或商品，可空" aria-label="产品" autocomplete="off" />
        <select v-if="showMeter" v-model="meter" aria-label="计量">
          <option value="all">全部计量</option>
          <option value="input">输入</option>
          <option value="output">输出</option>
        </select>
        <select v-model="kind" aria-label="计费项">
          <option value="all">全部计费项</option>
          <option value="token">Token</option>
          <option value="compute">算力</option>
          <option value="storage">存储</option>
          <option value="network">网络</option>
          <option value="image">图像</option>
          <option value="video">视频</option>
          <option value="speech">语音</option>
        </select>
        <button class="btn" type="submit" :disabled="loading">{{ loading ? '查询中…' : '查询' }}</button>
      </form>

      <div class="bill-formula" aria-label="账单金额计算公式">
        <div class="bill-term is-total">
          <span class="bill-label">账单金额</span>
          <span class="bill-amt">¥ {{ money(displayTotals.bill) }}</span>
        </div>
        <span class="bill-op" aria-hidden="true">=</span>
        <div class="bill-term">
          <span class="bill-label">计费金额</span>
          <span class="bill-amt">¥ {{ money(displayTotals.gross) }}</span>
        </div>
        <span class="bill-op" aria-hidden="true">−</span>
        <div class="bill-term">
          <span class="bill-label">折扣优惠金额</span>
          <span class="bill-amt">¥ {{ money(displayTotals.discount) }}</span>
        </div>
        <span class="bill-op" aria-hidden="true">−</span>
        <div class="bill-term">
          <span class="bill-label">代金券抵扣金额</span>
          <span class="bill-amt">¥ {{ money(displayTotals.gift) }}</span>
        </div>
      </div>
      <p class="muted tiny bill-usage-note">查询范围是开始日 00:00 到结束日 24:00（本地时间）。代金券抵扣来自赠送余额，账单金额来自账户余额。金额来自已有批价和流水，本页不重新计价。</p>
      <p v-if="error" class="alert err">{{ error }}</p>
      <p v-if="meterStale" class="bill-stale" role="status">计量已改，请重新查询。</p>
      <p v-if="notice" class="muted tiny bill-usage-note">{{ notice }}</p>

      <div class="bill-viewbar">
        <div class="asset-tabs" role="tablist">
          <button type="button" :class="{ on: viewMode === 'detail' }" @click="viewMode = 'detail'">明细</button>
          <button type="button" :class="{ on: viewMode === 'alloc' }" @click="viewMode = 'alloc'">分摊</button>
          <select v-if="viewMode === 'alloc'" v-model="allocDim" class="bill-dim" aria-label="分摊维度">
            <option value="">请选择分摊维度</option>
            <option value="minute">分钟级</option>
            <option value="key">按密钥</option>
            <option value="model">模型任务视图</option>
          </select>
        </div>
        <button class="btn secondary" type="button" :disabled="!canExport" :title="exportTitle" @click="exportCsv">导出</button>
      </div>

      <div class="table-wrap bill-table">
        <table>
          <thead>
            <tr>
              <th v-for="col in columns" :key="col.key" :class="{ num: col.num }">{{ col.label }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="!shown.length">
              <td :colspan="columns.length" class="bill-empty-cell">
                <div class="empty-art">
                  <svg viewBox="0 0 160 100" aria-hidden="true">
                    <ellipse cx="80" cy="82" rx="42" ry="7" fill="#efeaff" />
                    <path d="M54 70.5V46.5L80 32l26 14.5V70.5H54z" fill="#fbfaff" stroke="#ddd4ff" stroke-width="1.6" stroke-linejoin="round" />
                    <path d="M54 46.5L80 32l26 14.5" fill="#efeaff" stroke="#d4c9ff" stroke-width="1.6" stroke-linejoin="round" />
                    <rect x="73.5" y="54" width="13" height="16.5" rx="1.5" fill="#e6defc" />
                  </svg>
                  <p>{{ emptyText }}</p>
                </div>
              </td>
            </tr>
            <tr v-for="row in shown" :key="row.key">
              <td v-for="col in columns" :key="col.key" :class="[col.num ? 'num' : '', col.td]">{{ col.value(row) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
    <Orders v-else-if="section === 'orders'" />
    <Invoices v-else-if="section === 'invoices'" />
  </div>
</template>

<script setup>
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { hasCap } from '../auth'
import { downloadCSV } from '../csv-export'
import { exportBaseName, inclusiveTo } from '../export-range'
import Invoices from './Invoices.vue'
import Orders from './Orders.vue'

const route = useRoute()
const router = useRouter()
const canUsage = computed(() => hasCap('usage.read'))
const canOrders = computed(() => hasCap('order.read'))
const canInvoices = computed(() => hasCap('invoice.read'))

function allowedSection(name) {
  const allowed = {
    usage: canUsage.value,
    orders: canOrders.value,
    invoices: canInvoices.value,
  }
  if (allowed[name]) return name
  if ((!name || name === 'usage') && allowed.usage) return 'usage'
  return ['usage', 'orders', 'invoices'].find((id) => allowed[id]) || 'usage'
}

const section = computed(() => allowedSection(String(route.query.section || 'usage')))
const sectionNote = computed(() => {
  if (section.value === 'invoices') return '企业开票资料、申请与红冲。金额来自已出账账单，不能手填。'
  return ''
})

function openSection(name) {
  const next = allowedSection(name)
  const query = { ...route.query }
  if (next === 'usage') delete query.section
  else query.section = next
  router.replace({ path: '/billing-details', query })
}

function localToday() {
  const now = new Date()
  const pad = (n) => String(n).padStart(2, '0')
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())}`
}

const today = localToday()
const from = ref(today)
const to = ref(today)
const product = ref('')
const kind = ref('all')
const meter = ref('all')
const grain = ref('day')
const viewMode = ref('detail')
const allocDim = ref('')
const loading = ref(false)
const queried = ref(false)
const queriedMeter = ref('all')
// The days the table on screen was queried for. The export file is named from
// these, not from the date inputs, which can be edited after the query.
const queriedRange = ref({ from: '', to: '' })
const notice = ref('')
const error = ref('')
const rows = ref([])

const showMeter = computed(() => kind.value === 'all' || kind.value === 'token')
const activeView = computed(() => (viewMode.value === 'detail' ? 'detail' : allocDim.value))
const showTime = computed(() => activeView.value === 'detail' || activeView.value === 'minute')
const showKind = computed(() => kind.value === 'all' && (activeView.value === 'detail' || activeView.value === 'minute' || activeView.value === 'model'))
const showKey = computed(() => activeView.value === 'detail' || activeView.value === 'key' || activeView.value === '')
const meterStale = computed(() => queried.value && !loading.value && showMeter.value && meter.value !== queriedMeter.value)

const filtered = computed(() => {
  if (kind.value === 'all') return rows.value
  return rows.value.filter((row) => row.kind === kind.value)
})

const totals = computed(() => {
  let gift = 0
  let bill = 0
  let discount = 0
  for (const row of filtered.value) {
    gift += row.gift
    bill += row.bill
    discount += row.discount
  }
  return { gift, bill, discount, gross: bill + gift + discount }
})

const displayTotals = computed(() => (
  queried.value ? totals.value : { gift: 0, bill: 0, discount: 0, gross: 0 }
))

const shown = computed(() => {
  if (viewMode.value === 'alloc' && !allocDim.value) return []
  if (!queried.value) return []
  const source = filtered.value
  if (viewMode.value === 'detail') return source
  return groupRows(source, allocDim.value)
})

const columns = computed(() => {
  const cols = []
  const push = (key, label, value, extra = {}) => cols.push({ key, label, value, ...extra })
  if (showTime.value) push('time', '时间', (row) => row.minute || '—', { td: 'muted tiny' })
  if (showKind.value) push('kind', '计费项', (row) => (row.unitMix ? '混合' : kindLabel(row.kind)))
  if (showKey.value) {
    push('key', 'API Key', (row) => row.keyMask || '—', { td: 'mono tiny' })
    push('keyName', 'API Key 描述', (row) => row.keyName || '—')
  }
  push('model', '模型名称', (row) => row.model || '—', { td: 'mono tiny' })
  push('usage', '原始用量', (row) => qtyText(row.usage), { num: true })
  push('offset', '抵扣用量', (row) => offsetText(row), { num: true })
  push('unit', '用量单位', (row) => (row.unitMix ? '混合' : unitLabel(row.kind)))
  push('discount', '折扣优惠金额', (row) => money(row.discount), { num: true })
  push('gift', '代金券抵扣金额', (row) => money(row.gift), { num: true })
  push('bill', '账单金额', (row) => money(row.bill), { num: true, td: 'bill-strong' })
  return cols
})

const canExport = computed(() => queried.value && shown.value.length > 0 && !loading.value && !meterStale.value)

const emptyText = computed(() => {
  if (viewMode.value === 'alloc' && !allocDim.value) return '请选择分摊维度查看'
  if (loading.value && !queried.value) return '查询中…'
  if (error.value) return '查询没有完成，请看上方提示'
  if (!queried.value) return '暂无数据'
  if (kind.value === 'storage' || kind.value === 'network') return '这段时间没有这项按量用量。包月的存储和网络在订单里。'
  if (kind.value === 'compute') return '这段时间没有算力用量。'
  if (kind.value === 'token') return '这段时间没有 Token 用量。'
  if (kind.value === 'image' || kind.value === 'video' || kind.value === 'speech') return '这段时间没有这项生成用量。'
  return '这段时间没有用量。'
})

function groupRows(source, view) {
  const groups = new Map()
  for (const row of source) {
    const key = view === 'minute'
      ? `${row.minute}|${row.model}|${row.kind}`
      : view === 'key'
        ? row.keyMask
        : `${row.model}|${row.kind}`
    let prev = groups.get(key)
    if (!prev) {
      prev = {
        key,
        kind: row.kind,
        keyMask: row.keyMask,
        keyName: row.keyName,
        model: row.model,
        minute: row.minute,
        usage: 0,
        offsetUsage: 0,
        offsetUnknown: false,
        discount: 0,
        gift: 0,
        bill: 0,
        unitMix: false,
        modelMix: false,
      }
      groups.set(key, prev)
    } else if (prev.model !== row.model) {
      prev.modelMix = true
    }
    if (prev.kind !== row.kind) prev.unitMix = true
    prev.usage += row.usage
    if (row.offsetUsage == null) prev.offsetUnknown = true
    else prev.offsetUsage += row.offsetUsage
    prev.discount += row.discount
    prev.gift += row.gift
    prev.bill += row.bill
  }
  return [...groups.values()].map((row) => ({
    ...row,
    model: row.modelMix ? '多个' : row.model,
  }))
}

function money(v) {
  const n = Number(v) || 0
  const trimmed = n.toFixed(8).replace(/0+$/, '').replace(/\.$/, '')
  const dot = trimmed.indexOf('.')
  const frac = dot < 0 ? '' : trimmed.slice(dot + 1)
  if (frac.length >= 2) return trimmed
  const whole = dot < 0 ? trimmed : trimmed.slice(0, dot)
  return `${whole}.${frac.padEnd(2, '0')}`
}

function offsetText(row) {
  if (row.offsetUsage == null || row.offsetUnknown) return '—'
  return qtyText(row.offsetUsage)
}

function qtyText(v) {
  const n = Number(v) || 0
  if (Number.isInteger(n)) return String(n)
  return n.toFixed(2).replace(/0+$/, '').replace(/\.$/, '')
}

function kindLabel(kindName) {
  return { token: 'Token', compute: '算力', storage: '存储', network: '网络', image: '图像', video: '视频', speech: '语音' }[kindName] || 'Token'
}

function unitLabel(kindName) {
  return { token: 'tokens', compute: 'GPU·秒', storage: 'GB·月', network: '月', image: '张', video: '秒', speech: '万字符' }[kindName] || 'tokens'
}

function parseExtra(raw) {
  if (!raw) return {}
  if (typeof raw === 'object') return raw
  try { return JSON.parse(raw) } catch { return {} }
}

function itemKind(item) {
  const extra = parseExtra(item.extra_usage)
  const mediaKind = extra.media?.kind
  if (mediaKind === 'image' || extra.media?.unit === 'image') return 'image'
  if (mediaKind === 'video' || extra.media?.unit === 'video_second') return 'video'
  if (mediaKind === 'speech' || extra.media?.unit === 'chars_10k') return 'speech'
  if (extra.compute_usage) return 'compute'
  if (extra.storage_usage) return 'storage'
  if (extra.network_usage) return 'network'
  const sku = String(item.sku_code || '')
  if (/storage/i.test(sku)) return 'storage'
  if (/net/i.test(sku)) return 'network'
  if (/gpu|compute/i.test(sku)) return 'compute'
  return 'token'
}

function usageOf(item, itemKindName) {
  const extra = parseExtra(item.extra_usage)
  if (itemKindName === 'image' || itemKindName === 'video' || itemKindName === 'speech') return Number(extra.media?.quantity) || 0
  if (itemKindName === 'compute') return Number(extra.compute_usage?.gpu_seconds) || 0
  if (itemKindName === 'storage' || itemKindName === 'network') return Number(extra.quantity) || 0
  if (meter.value === 'input') return Number(item.prompt_tokens) || 0
  if (meter.value === 'output') return Number(item.completion_tokens) || 0
  return Number(item.total_tokens) || Number(item.prompt_tokens || 0) + Number(item.completion_tokens || 0)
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
  const start = dayStart(from.value)
  const end = dayStart(to.value)
  end.setDate(end.getDate() + 1)
  if (!(start < end) || Number.isNaN(start.getTime())) {
    error.value = '结束日期不能早于开始日期'
    return
  }
  loading.value = true
  error.value = ''
  notice.value = ''
  const asked = { from: from.value, to: to.value }
  try {
    const model = product.value.trim()
    const usage = await fetchPages((page) => {
      const q = new URLSearchParams()
      q.set('page', String(page))
      q.set('page_size', '100')
      q.set('from', start.toISOString())
      // the usage list reads `to` as inclusive: up to, not including, the next midnight
      q.set('to', inclusiveTo(end.toISOString()))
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
    const appliedMeter = meter.value
    rows.value = (usage.items || []).map((item) => {
      const moneyRow = byRequest.get(item.request_id) || { gift: 0, cash: 0, discount: 0 }
      const prefix = item.token_prefix || ''
      const rowKind = itemKind(item)
      return {
        key: item.request_id,
        kind: rowKind,
        keyMask: prefix ? `sk-${prefix}…` : (item.resource_id ? String(item.resource_id).slice(0, 10) + '…' : '—'),
        keyName: names.get(prefix) || (rowKind === 'token' ? '—' : kindLabel(rowKind)),
        model: item.model || item.sku_code || '—',
        minute: localMinute(item.created_at),
        usage: usageOf(item, rowKind),
        offsetUsage: moneyRow.gift ? null : 0,
        discount: moneyRow.discount,
        gift: moneyRow.gift,
        bill: moneyRow.cash,
      }
    })
    queriedMeter.value = appliedMeter
    queriedRange.value = asked
    queried.value = true
  } catch (e) {
    error.value = e.message
    rows.value = []
    queried.value = true
    queriedMeter.value = meter.value
  } finally {
    loading.value = false
  }
}

const exportTitle = computed(() => (
  canExport.value ? '导出下面这张表。日期区间就是上面查询用的开始和结束日期' : '先查询，有数据后才能导出'
))

const VIEW_NAMES = { detail: '明细', minute: '分钟级分摊', key: '按密钥分摊', model: '按模型分摊' }

// Exports the table on screen (the view, the 计费项 filter and the days that were
// queried). The days are chosen with the query's own date pickers, so there is no
// separate export panel; the file is named after the days that were queried.
// It goes through the shared CSV writer: cells that start with = + - @ (an API
// Key description or a model name can) are neutralised, and Excel opens it right.
function exportCsv() {
  if (!canExport.value) return
  const cols = columns.value.map((col) => ({ title: col.label, get: col.value }))
  const base = `用量${VIEW_NAMES[activeView.value] || '明细'}`
  downloadCSV(exportBaseName(base, queriedRange.value), cols, shown.value)
}
</script>

<style scoped>
.bill-sections { margin-bottom: 0.35rem; }
.bill-section-note { margin: 0 0 0.85rem; }
.bill-usage { margin-top: 0.35rem; }

.bill-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.6rem;
  margin-bottom: 1.15rem;
}
.bill-toolbar select,
.bill-toolbar .bill-product {
  width: auto;
  flex: 0 1 auto;
  min-height: 2.35rem;
  padding: 0.38rem 0.7rem;
  border-radius: 0.65rem;
  font-size: 0.875rem;
  background: #fff;
}
.bill-toolbar select[aria-label="统计口径"] { min-width: 5.2rem; }
.bill-toolbar select[aria-label="计量"] { min-width: 7.2rem; }
.bill-toolbar select[aria-label="计费项"] { min-width: 8.4rem; }
.bill-product { min-width: 11rem; }
.bill-toolbar .btn {
  min-height: 2.35rem;
  padding: 0.38rem 1.05rem;
}
.bill-range {
  display: flex;
  align-items: center;
  gap: 0.15rem;
  min-height: 2.35rem;
  padding: 0 0.45rem;
  border: 1px solid var(--line);
  border-radius: 0.65rem;
  background: #fff;
}
.bill-range:focus-within {
  border-color: rgba(109, 74, 255, 0.45);
  box-shadow: 0 0 0 4px rgba(109, 74, 255, 0.14);
}
.bill-range input {
  width: 10.2rem;
  border: 0;
  border-radius: 0.4rem;
  box-shadow: none;
  padding: 0.32rem 0.15rem;
  background: transparent;
}
.bill-range input:focus { box-shadow: none; }
.bill-range-sep { color: #b0b6c6; padding: 0 0.15rem; }

.bill-formula {
  display: flex;
  align-items: flex-end;
  flex-wrap: wrap;
  gap: 0.85rem 1.35rem;
  margin: 0.1rem 0 0.55rem;
}
.bill-term {
  display: flex;
  flex-direction: column;
  gap: 0.28rem;
  min-width: 6.5rem;
}
.bill-label {
  font-size: 0.8125rem;
  font-weight: 500;
  letter-spacing: 0.01em;
  line-height: 1.2;
  color: #9aa3b5;
}
.bill-amt {
  font-size: 1.2rem;
  font-weight: 650;
  letter-spacing: 0.01em;
  line-height: 1.15;
  color: #1c1d27;
  font-variant-numeric: tabular-nums;
}
.bill-term.is-total .bill-label {
  color: var(--accent);
  font-size: 0.875rem;
  font-weight: 650;
}
.bill-term.is-total .bill-amt {
  color: var(--accent);
  font-size: 1.7rem;
  font-weight: 700;
  letter-spacing: -0.02em;
}
.bill-op {
  align-self: flex-end;
  margin-bottom: 0.15rem;
  font-size: 1.15rem;
  font-weight: 500;
  line-height: 1;
  color: #b0b6c6;
}
.bill-usage-note { margin: 0 0 0.75rem; line-height: 1.55; }
.bill-stale {
  margin: -0.35rem 0 0.75rem;
  font-size: 0.8125rem;
  color: #8a6d1a;
}

.bill-viewbar {
  display: flex;
  align-items: stretch;
  justify-content: space-between;
  gap: 1rem;
  border-bottom: 1px solid var(--line);
  margin: 0.15rem 0 0.85rem;
}
.bill-viewbar .asset-tabs {
  flex: 1;
  align-items: stretch;
  gap: 1.15rem;
  margin: 0;
  border-bottom: 0;
}
.bill-viewbar .asset-tabs button { padding: 0.65rem 0.05rem 0.7rem; }
.bill-dim {
  width: auto;
  flex: 0 0 auto;
  align-self: center;
  min-width: 11rem;
  min-height: 2.15rem;
  margin: 0.3rem 0;
  padding: 0.28rem 0.65rem;
  border-radius: 0.55rem;
  font-size: 0.8125rem;
  background: #fff;
}
.bill-viewbar .btn {
  align-self: center;
  margin: 0.35rem 0;
  box-shadow: none;
}

.bill-table {
  background: #fff;
  border: 1px solid var(--line);
  border-radius: 0.9rem;
  overflow: auto;
}
.bill-table table { min-width: 100%; }
.bill-table th,
.bill-table td {
  white-space: nowrap;
  padding: 0.72rem 0.85rem;
}
.bill-table th {
  letter-spacing: 0;
  text-transform: none;
  font-size: 0.75rem;
  font-weight: 600;
  color: #8b93a7;
  background: #f6f7fb;
}
.bill-table .bill-strong { font-weight: 650; }
.bill-table td.bill-empty-cell {
  white-space: normal;
  border-bottom: 0;
  padding: 0;
  text-align: center;
}
.bill-table tbody tr:hover td.bill-empty-cell { background: transparent; }
.bill-empty-cell .empty-art { padding: 3.6rem 1rem 4rem; }
.bill-empty-cell .empty-art p {
  max-width: 26rem;
  margin: 0.2rem auto 0;
  line-height: 1.55;
}

@media (max-width: 860px) {
  .bill-toolbar .btn { width: auto; }
  .bill-range { width: 100%; }
  .bill-range input { flex: 1; width: auto; min-width: 0; }
  .bill-product { flex: 1 1 12rem; }
  .bill-viewbar { align-items: flex-start; }
  .bill-viewbar .asset-tabs { flex-wrap: wrap; }
}
</style>
