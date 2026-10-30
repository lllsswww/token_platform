<template>
  <section class="card">
    <p class="lead tight muted">
      {{ portal
        ? '只展示扣费成功与充值 / 退款；冻结与释放不占用列表。'
        : '默认只列出扣费成功（账户余额 / 赠送余额）与充值、退款；冻结与释放不展示。' }}
    </p>
    <div v-if="error" class="alert err">{{ error }}</div>

    <form class="filter-board" @submit.prevent="applyFilters">
      <label v-if="canPickTenant">
        租户
        <TenantSelect v-model="filters.tenant_id" :tenants="tenants" clearable empty-label="全部" placeholder="全部" />
      </label>
      <label>
        类型
        <select v-model="filters.type">
          <option value="">扣费与充退</option>
          <option value="CHARGE">账户余额扣费</option>
          <option value="GIFT_CHARGE">赠送余额扣费</option>
          <option value="TOPUP">充值</option>
          <option value="REFUND">退款</option>
        </select>
      </label>
      <label>
        开始时间
        <input v-model="filters.from" type="datetime-local" />
      </label>
      <label>
        结束时间
        <input v-model="filters.to" type="datetime-local" />
      </label>
      <label class="filter-span">
        请求号
        <input v-model="filters.request_id" class="mono" placeholder="完整 request_id" />
      </label>
      <div class="filter-actions">
        <button class="btn" type="submit" :disabled="loading">筛选</button>
        <button class="btn secondary" type="button" :disabled="loading" @click="reset">重置</button>
      </div>
    </form>

    <div v-if="!loading && !groups.length" class="empty-board" style="padding: 20px 8px;">
      <p class="lead">{{ timeFiltered ? '这段时间没有流水。' : '还没有流水。' }}</p>
    </div>

    <div v-else class="ledger-groups">
      <article v-for="g in groups" :key="g.key" class="ledger-group">
        <header class="ledger-group-head">
          <div class="ledger-group-id">
            <span class="stat-kicker">请求</span>
            <router-link
              v-if="canUsage && g.request_id"
              class="usage-link mono"
              :to="{ path: '/account-center', query: { section: 'usage', request_id: g.request_id } }"
              :title="g.request_id"
            >{{ shortId(g.request_id) }}</router-link>
            <span v-else-if="g.request_id" class="mono" :title="g.request_id">{{ shortId(g.request_id) }}</span>
            <span v-else class="muted">账户变动</span>
          </div>
          <div class="ledger-group-meta muted tiny">
            <span>{{ formatTime(g.latest_at) }}</span>
            <span v-if="g.summary">{{ g.summary }}</span>
          </div>
        </header>

        <div class="table-wrap">
          <table class="ledger-table bill-compact-table">
            <thead>
              <tr>
                <th>时间</th>
                <th>类型</th>
                <th class="num">金额</th>
                <th class="num">用量</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              <template v-for="item in g.items" :key="item.id">
                <tr>
                  <td class="muted tiny">{{ formatClock(item.created_at) }}</td>
                  <td>
                    <span class="badge" :class="typeClass(item.type)" :title="item.type">{{ typeLabel(item.type) }}</span>
                  </td>
                  <td class="num money" :class="amountClass(item.type)">
                    {{ formatMoney(item.amount) }}
                    <span v-if="item.currency && item.currency !== 'CNY'" class="muted tiny">{{ item.currency }}</span>
                  </td>
                  <td class="num mono muted">{{ tokensLabel(item) }}</td>
                  <td class="num">
                    <button
                      v-if="ratingOf(item)"
                      class="btn link btn-sm"
                      type="button"
                      @click="toggleRating(item.id)"
                    >{{ openRating[item.id] ? '收起计价' : '计价明细' }}</button>
                    <span v-else-if="item.price_version" class="muted tiny" :title="'价格版本'">v{{ item.price_version }}</span>
                  </td>
                </tr>
                <tr v-if="openRating[item.id] && ratingCard(item)" class="ledger-rating-row">
                  <td colspan="5">
                    <div class="ledger-rating-panel">
                      <p class="ledger-rating-sum muted tiny">
                        实扣 <strong class="money">{{ formatLineMoney(ratingCard(item).cost_real) }}</strong>
                        <template v-if="showList(ratingCard(item))">
                          · 标价 {{ formatLineMoney(ratingCard(item).list_amount) }}
                        </template>
                        <template v-if="showFx(ratingCard(item))">
                          · 汇率 {{ formatCoef(ratingCard(item).fx_rate) }}
                        </template>
                        <template v-if="item.price_version"> · 价 v{{ item.price_version }}</template>
                      </p>
                      <table class="bill-compact-table">
                        <thead>
                          <tr>
                            <th>计费项</th>
                            <th class="num">数量</th>
                            <th class="num">单价</th>
                            <th v-if="ratingCard(item).hasCoef" class="num">阶梯</th>
                            <th v-if="ratingCard(item).hasCoef" class="num">时段</th>
                            <th class="num">小计</th>
                          </tr>
                        </thead>
                        <tbody>
                          <tr v-for="(ln, i) in ratingCard(item).lines" :key="item.id + '-ln-' + i">
                            <td>{{ meterLabel(ln.meter) }}</td>
                            <td class="num mono">{{ formatInt(ln.quantity) }}</td>
                            <td class="num mono">{{ unitPriceLabel(ln) }}</td>
                            <td v-if="ratingCard(item).hasCoef" class="num mono">{{ formatCoef(ln.tier_coef) }}</td>
                            <td v-if="ratingCard(item).hasCoef" class="num mono">{{ formatCoef(ln.time_coef) }}</td>
                            <td class="num money">{{ formatLineMoney(ln.list_amount) }}</td>
                          </tr>
                          <tr v-if="ratingCard(item).lines.length" class="ledger-rating-total">
                            <td>合计</td>
                            <td></td>
                            <td></td>
                            <td v-if="ratingCard(item).hasCoef"></td>
                            <td v-if="ratingCard(item).hasCoef"></td>
                            <td class="num money">{{ formatLineMoney(ratingCard(item).subtotal) }}</td>
                          </tr>
                          <tr v-if="!ratingCard(item).lines.length">
                            <td :colspan="ratingCard(item).hasCoef ? 6 : 4" class="muted">无有效计费量</td>
                          </tr>
                        </tbody>
                      </table>
                    </div>
                  </td>
                </tr>
              </template>
            </tbody>
          </table>
        </div>
      </article>
    </div>

    <div class="pager" v-if="total > 0">
      <span class="muted">第 {{ page }} / {{ pages }} 页 · {{ total }} 条</span>
      <div class="actions">
        <button class="btn secondary btn-sm" type="button" :disabled="page <= 1 || loading" @click="goPage(page - 1)">上一页</button>
        <button class="btn secondary btn-sm" type="button" :disabled="page >= pages || loading" @click="goPage(page + 1)">下一页</button>
      </div>
    </div>
  </section>

  <section class="card" v-if="anomalies.length">
    <h2 class="section-label" style="margin-top:0;">超估差额</h2>
    <p class="muted tiny">实费高于冻结估额时记在这里；入账仍以估额为上限。</p>
    <div class="table-wrap">
      <table class="bill-compact-table">
        <thead>
          <tr>
            <th>请求</th>
            <th class="num">估额</th>
            <th class="num">实费</th>
            <th class="num">差额</th>
            <th>状态</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="a in anomalies" :key="a.id">
            <td class="mono" :title="a.request_id">{{ shortId(a.request_id) }}</td>
            <td class="num money">{{ formatMoney(a.cost_est) }}</td>
            <td class="num money">{{ formatMoney(a.cost_real) }}</td>
            <td class="num money amt-frozen">{{ formatMoney(a.gap) }}</td>
            <td><span class="badge warn">{{ anomalyStatus(a.status) }}</span></td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api'
import { hasCap, isTenantScope, session } from '../auth'
import { toMillionPrice } from '../token-price'
import TenantSelect from '../components/TenantSelect.vue'

const route = useRoute()
const items = ref([])
const anomalies = ref([])
const tenants = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const loading = ref(false)
const error = ref('')
const openRating = reactive({})
const filters = reactive({ tenant_id: '', type: '', request_id: '', from: '', to: '' })

const portal = computed(() => isTenantScope())
const timeFiltered = computed(() => !!(filters.from || filters.to))
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const canUsage = computed(() => hasCap('usage.read'))
const pages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))

/** Keep API order; cluster consecutive same request_id so HOLD/CHARGE/RELEASE read as one story. */
const groups = computed(() => {
  const out = []
  for (const item of items.value) {
    const rid = String(item.request_id || '').trim()
    const key = rid || `row-${item.id}`
    const last = out[out.length - 1]
    if (last && last.request_id === rid && rid) {
      last.items.push(item)
      if (item.created_at && (!last.latest_at || item.created_at > last.latest_at)) {
        last.latest_at = item.created_at
      }
    } else {
      out.push({
        key: `${key}-${item.id}`,
        request_id: rid,
        latest_at: item.created_at,
        items: [item],
      })
    }
  }
  for (const g of out) {
    g.summary = groupSummary(g.items)
  }
  return out
})

function groupSummary(rows) {
  const types = new Set(rows.map((r) => r.type))
  if (types.has('CHARGE') || types.has('GIFT_CHARGE') || types.has('BUNDLE_CHARGE')) {
    const charged = rows
      .filter((r) => r.type === 'CHARGE' || r.type === 'GIFT_CHARGE' || r.type === 'BUNDLE_CHARGE')
      .reduce((n, r) => n + Number(r.amount || 0), 0)
    return `实扣 ${formatMoney(charged)}`
  }
  if (types.has('TOPUP')) return '充值'
  if (types.has('REFUND')) return '退款'
  return ''
}

function formatMoney(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return v || '0'
  if (n === 0) return '0'
  return n.toFixed(4).replace(/\.?0+$/, '') || '0'
}

function formatPrice(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return v || '0'
  if (n === 0) return '0'
  return n.toFixed(6).replace(/\.?0+$/, '')
}

function formatLineMoney(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return '0.00'
  const trimmed = n.toFixed(8).replace(/0+$/, '').replace(/\.$/, '')
  const dot = trimmed.indexOf('.')
  const frac = dot < 0 ? '' : trimmed.slice(dot + 1)
  if (frac.length >= 2) return trimmed
  const whole = dot < 0 ? trimmed : trimmed.slice(0, dot)
  return `${whole}.${frac.padEnd(2, '0')}`
}

function unitPriceLabel(ln) {
  const unit = ln?.unit || '1k_tokens'
  if (unit === '1k_tokens') return `${toMillionPrice(ln.unit_price) || '0'} 元/百万 tokens`
  if (unit === 'count') return `${formatPrice(ln.unit_price)} 元/次`
  return `${formatLineMoney(ln.unit_price)} 元`
}

function formatCoef(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return v || '1'
  if (Math.abs(n - 1) < 1e-12) return '1'
  return n.toFixed(4).replace(/\.?0+$/, '')
}

function formatInt(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return v ?? '0'
  return String(Math.trunc(n))
}

function formatTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function formatClock(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function shortId(id) {
  if (!id) return '—'
  return id.length > 12 ? `${id.slice(0, 8)}…` : id
}

function tokensLabel(item) {
  const inn = Number(item.input_tokens) || 0
  const out = Number(item.output_tokens) || 0
  if (!inn && !out) return '—'
  return `${inn} → ${out}`
}

function typeLabel(type) {
  return {
    HOLD: '冻结',
    CHARGE: '账户余额扣费',
    GIFT_CHARGE: '赠送余额扣费',
    BUNDLE_CHARGE: '套餐扣费',
    RELEASE: '释放',
    TOPUP: '充值',
    REFUND: '退款',
  }[type] || type || '—'
}

function typeClass(type) {
  if (type === 'HOLD') return 'tone-frozen'
  if (type === 'CHARGE' || type === 'GIFT_CHARGE' || type === 'BUNDLE_CHARGE' || type === 'TOPUP' || type === 'REFUND') return 'tone-available'
  return 'off'
}

function amountClass(type) {
  if (type === 'HOLD') return 'amt-frozen'
  if (type === 'CHARGE' || type === 'GIFT_CHARGE' || type === 'BUNDLE_CHARGE' || type === 'TOPUP' || type === 'REFUND') return 'amt-available'
  return ''
}

function anomalyStatus(s) {
  if (s === 'pending') return '待核'
  if (s === 'settled') return '已结'
  return s || '—'
}

function ratingOf(item) {
  let raw = item?.rating_detail
  if (!raw) return null
  if (typeof raw === 'string') {
    try { raw = JSON.parse(raw) } catch { return null }
  }
  if (!raw || typeof raw !== 'object' || !Array.isArray(raw.lines) || !raw.lines.length) return null
  return raw
}

function coefActive(v) {
  const n = Number(v)
  return Number.isFinite(n) && Math.abs(n - 1) > 1e-12
}

function ratingCard(item) {
  const doc = ratingOf(item)
  if (!doc) return null
  const lines = (doc.lines || []).filter((ln) => Number(ln.quantity) > 0 || Number(ln.list_amount) > 0)
  const hasCoef = (doc.lines || []).some((ln) => coefActive(ln.tier_coef) || coefActive(ln.time_coef))
  const subtotal = Math.round(lines.reduce((n, ln) => n + (Number(ln.list_amount) || 0), 0) * 1e8) / 1e8
  return {
    cost_real: doc.cost_real,
    list_amount: doc.list_amount,
    list_currency: doc.list_currency,
    fx_rate: doc.fx_rate,
    lines,
    hasCoef,
    subtotal,
  }
}

function showList(card) {
  if (!card) return false
  const a = Number(card.list_amount)
  const b = Number(card.cost_real)
  return Number.isFinite(a) && Number.isFinite(b) && Math.abs(a - b) > 1e-12
}

function showFx(card) {
  if (!card) return false
  const n = Number(card.fx_rate)
  return Number.isFinite(n) && Math.abs(n - 1) > 1e-12
}

function meterLabel(meter) {
  return {
    input: '输入',
    output: '输出',
    cache_read: '缓存读',
    cache_write: '缓存写',
    reasoning: '推理',
    tool_call: '工具调用',
    settlement_gap: '超出预冻结补扣',
  }[meter] || meter || '—'
}

function toggleRating(id) {
  openRating[id] = !openRating[id]
}

function toRFC3339(local) {
  if (!local) return ''
  const d = new Date(local)
  if (Number.isNaN(d.getTime())) return ''
  return d.toISOString()
}

function query() {
  const q = new URLSearchParams()
  q.set('page', String(page.value))
  q.set('page_size', String(pageSize))
  if (filters.tenant_id) q.set('tenant_id', filters.tenant_id)
  if (filters.type) q.set('type', filters.type)
  if (filters.request_id.trim()) q.set('request_id', filters.request_id.trim())
  const from = toRFC3339(filters.from)
  const to = toRFC3339(filters.to)
  if (from) q.set('from', from)
  if (to) q.set('to', to)
  return q.toString()
}

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listLedger(query())
    items.value = data.items || []
    total.value = data.total || 0
    page.value = data.page || page.value
    for (const k of Object.keys(openRating)) delete openRating[k]
    if (hasCap('ledger.read')) {
      try { anomalies.value = (await api.listAnomalies()).items || [] } catch { anomalies.value = [] }
    }
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

function applyFilters() {
  page.value = 1
  refresh()
}

function reset() {
  filters.tenant_id = ''
  filters.type = ''
  filters.request_id = ''
  filters.from = ''
  filters.to = ''
  page.value = 1
  refresh()
}

function goPage(p) {
  page.value = p
  refresh()
}

onMounted(async () => {
  if (route.query.request_id) filters.request_id = String(route.query.request_id)
  if (hasCap('tenant.read')) {
    try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
  }
  await refresh()
})
</script>
