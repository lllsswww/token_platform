<template>
  <section class="card">
    <p v-if="!portal" class="lead tight">同一 request_id 下赠送 / 套餐 / 现金分桶扣费；充值 TOPUP，退款 REFUND。</p>
    <div v-if="error" class="alert err">{{ error }}</div>

    <form class="filter-board" @submit.prevent="applyFilters">
      <label v-if="canPickTenant">
        租户
        <TenantSelect v-model="filters.tenant_id" :tenants="tenants" clearable empty-label="全部租户" placeholder="全部租户" />
      </label>
      <label>
        类型
        <select v-model="filters.type">
          <option value="">全部</option>
          <option value="HOLD">冻结</option>
          <option value="CHARGE">现金扣费</option>
          <option value="GIFT_CHARGE">赠送扣费</option>
          <option value="BUNDLE_CHARGE">套餐扣费</option>
          <option value="RELEASE">释放</option>
          <option value="TOPUP">充值</option>
          <option value="REFUND">退款</option>
        </select>
      </label>
      <label class="filter-span">
        Request ID
        <input v-model="filters.request_id" class="mono" placeholder="精确匹配" />
      </label>
      <div class="filter-actions">
        <button class="btn" type="submit" :disabled="loading">筛选</button>
        <button class="btn secondary" type="button" :disabled="loading" @click="reset">重置</button>
      </div>
    </form>

    <div class="table-wrap">
      <table class="ledger-table">
        <thead>
          <tr>
            <th>时间</th>
            <th>类型</th>
            <th class="num">金额</th>
            <th>币种</th>
            <th class="num">tokens</th>
            <th>版本</th>
            <th>request_id</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!loading && items.length === 0">
            <td colspan="7" class="muted">{{ portal ? '还没有流水。' : '还没有流水。成功请求先 HOLD，结算后按赠送 → 套餐 → 现金扣费，再 RELEASE。' }}</td>
          </tr>
          <template v-for="item in items" :key="item.id">
            <tr>
              <td>{{ formatTime(item.created_at) }}</td>
              <td><span class="badge" :class="typeClass(item.type)" :title="item.type">{{ typeLabel(item.type) }}</span></td>
              <td class="num money" :class="amountClass(item.type)">{{ formatMoney(item.amount) }}</td>
              <td class="muted">{{ item.currency }}</td>
              <td class="num mono">{{ item.input_tokens }} + {{ item.output_tokens }}</td>
              <td class="mono">{{ item.price_version || '—' }}</td>
              <td>
                <router-link
                  v-if="canUsage && item.request_id"
                  class="usage-link mono"
                  :to="{ path: '/usage', query: { request_id: item.request_id } }"
                >{{ shortId(item.request_id) }}</router-link>
                <span v-else class="mono">{{ shortId(item.request_id) }}</span>
              </td>
            </tr>
            <tr v-if="ratingOf(item)">
              <td colspan="7">
                <p class="muted tiny">结算 {{ ratingOf(item).cost_real }} · 标价 {{ ratingOf(item).list_amount }} {{ ratingOf(item).list_currency }} · 汇率 {{ ratingOf(item).fx_rate }}</p>
                <table>
                  <thead>
                    <tr>
                      <th>计费项</th>
                      <th class="num">数量</th>
                      <th class="num">单价</th>
                      <th class="num">阶梯</th>
                      <th class="num">时段</th>
                      <th class="num">标价金额</th>
                    </tr>
                  </thead>
                  <tbody>
                    <tr v-for="(ln, i) in ratingOf(item).lines || []" :key="item.id + '-' + i">
                      <td>{{ meterLabel(ln.meter) }}</td>
                      <td class="num mono">{{ ln.quantity }}</td>
                      <td class="num mono">{{ ln.unit_price }}</td>
                      <td class="num mono">{{ ln.tier_coef }}</td>
                      <td class="num mono">{{ ln.time_coef }}</td>
                      <td class="num money">{{ ln.list_amount }}</td>
                    </tr>
                  </tbody>
                </table>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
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
    <h2 class="section-label" style="margin-top:0;">待核异常</h2>
    <p class="muted tiny">{{ portal ? '真实费用高于冻结估额时，差额记在这里。' : '真实费用超冻时入账封顶为估额，差额记在这里，不会超冻扣款。' }}</p>
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>request_id</th>
            <th class="num">估额</th>
            <th class="num">真实</th>
            <th class="num">差额</th>
            <th>状态</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="a in anomalies" :key="a.id">
            <td class="mono">{{ a.request_id }}</td>
            <td class="num money">{{ formatMoney(a.cost_est) }}</td>
            <td class="num money">{{ formatMoney(a.cost_real) }}</td>
            <td class="num money amt-frozen">{{ formatMoney(a.gap) }}</td>
            <td><span class="badge warn">{{ a.status }}</span></td>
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
const filters = reactive({ tenant_id: '', type: '', request_id: '' })

const portal = computed(() => isTenantScope())
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const canUsage = computed(() => hasCap('usage.read'))
const pages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return String(v || '0.0000')
}

function formatTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function shortId(id) {
  if (!id) return '—'
  return id.length > 12 ? `${id.slice(0, 8)}…` : id
}

function typeLabel(type) {
  return {
    HOLD: '冻结',
    CHARGE: '现金扣费',
    GIFT_CHARGE: '赠送扣费',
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

function ratingOf(item) {
  let raw = item?.rating_detail
  if (!raw) return null
  if (typeof raw === 'string') {
    try { raw = JSON.parse(raw) } catch { return null }
  }
  if (!raw || typeof raw !== 'object' || !Array.isArray(raw.lines) || !raw.lines.length) return null
  return raw
}

function meterLabel(meter) {
  return {
    input: '输入',
    output: '输出',
    cache_read: '缓存读',
    cache_write: '缓存写',
    reasoning: '推理',
    tool_call: '工具调用',
  }[meter] || meter || '—'
}

function query() {
  const q = new URLSearchParams()
  q.set('page', String(page.value))
  q.set('page_size', String(pageSize))
  if (filters.tenant_id) q.set('tenant_id', filters.tenant_id)
  if (filters.type) q.set('type', filters.type)
  if (filters.request_id.trim()) q.set('request_id', filters.request_id.trim())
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
