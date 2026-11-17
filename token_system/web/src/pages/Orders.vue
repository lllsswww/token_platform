<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">商品订单</div>
      <div class="hero-money">{{ items.length }}</div>
      <p class="muted tiny">{{ portal ? '从商品广场下单。预付入账请到充值页。' : '只核对，不能代客下单。' }}</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">待支付</div>
      <div class="hero-money">{{ createdCount }}</div>
      <p class="muted tiny">在下面的订单上确认支付。结清后资源单进入开通。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">已完成金额</div>
      <div class="hero-money amt-available">{{ formatMoney(completedSum) }}</div>
      <p class="muted tiny">开通成功后订单自动完成。失败留在已支付，到开通页重试。</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>

    <p v-if="portal" class="muted tiny">商品在<router-link to="/catalog">商品广场</router-link>里下单。支付和关闭在这张订单上完成。</p>
    <p v-else class="muted tiny">这里只核对订单。下单、支付和关闭在客户侧完成。开通状态在<router-link to="/provisioning">开通</router-link>。</p>

    <form class="filter-board" @submit.prevent="applyFilters">
      <label>
        开始时间
        <input v-model="from" type="datetime-local" />
      </label>
      <label>
        结束时间
        <input v-model="to" type="datetime-local" />
      </label>
      <div class="filter-actions">
        <button class="btn" type="submit" :disabled="loading">筛选</button>
        <button class="btn secondary" type="button" :disabled="loading" @click="resetFilters">重置</button>
        <CsvExportButton filename="订单" :columns="exportColumns" :rows="items" :fetch-page="fetchExportPage" date-label="下单时间" />
      </div>
    </form>

    <div class="order-list">
      <article v-if="!loading && items.length === 0" class="empty-board" style="padding: 28px 8px;">
        <p class="lead">{{ emptyText }}</p>
      </article>
      <article v-for="row in items" :key="row.order_no" class="order-card">
        <header class="order-card-head">
          <div>
            <div class="account-name">{{ row.tenant_name || ('租户 #' + row.tenant_id) }}</div>
            <div class="muted tiny mono">{{ row.order_no }} · {{ skuOf(row) }}</div>
            <div v-if="purchaseLabel(row)" class="muted tiny">{{ purchaseLabel(row) }}</div>
            <div class="muted tiny" v-if="isResource(row)">资源单：支付结清后开通，成功后自动完成。</div>
            <div class="muted tiny" v-else>历史预付订单。新的入账请走充值。</div>
          </div>
          <div class="order-amount">
            <div class="stat-kicker">{{ statusLabel(row.status) }}</div>
            <div class="stat-value money">{{ formatMoney(row.total_amount) }}</div>
          </div>
        </header>
        <ul v-if="row.items?.length" class="step-list" style="margin:8px 0 0;">
          <li v-for="it in row.items" :key="it.sku_code + it.amount">
            <strong>{{ it.sku_code }}</strong>
            <span class="muted tiny"> × {{ it.quantity }} · {{ formatMoney(it.amount) }}</span>
          </li>
        </ul>
        <ol class="timeline">
          <li v-for="step in row.timeline" :key="step.key" :class="{ done: step.done }">
            <span class="timeline-dot"></span>
            <div>
              <strong>{{ step.label }}</strong>
              <span class="muted tiny">{{ step.at ? formatTime(step.at) : '未到达' }}</span>
            </div>
          </li>
        </ol>
        <div v-if="refundText(row)" class="muted tiny" style="margin-top:8px;">{{ refundText(row) }}</div>
        <div v-if="payingNo === row.order_no" class="order-pay">
          <p class="muted tiny">模拟支付，确认后立即入账，不会打开微信或支付宝。</p>
          <p v-if="Number(row.total_amount) === 0" class="muted tiny">这笔开通款为 0，确认后直接进入开通。</p>
          <div class="cashier-methods" role="radiogroup" aria-label="支付方式">
            <button
              v-for="item in methods"
              :key="item.id"
              type="button"
              class="cashier-method"
              :class="{ on: method === item.id }"
              role="radio"
              :aria-checked="method === item.id"
              @click="method = item.id"
            >
              <span class="cashier-mark" :class="item.id" aria-hidden="true">{{ item.mark }}</span>
              <span>
                <strong>{{ item.name }}</strong>
                <span class="muted tiny">{{ item.hint }}</span>
              </span>
            </button>
          </div>
        </div>
        <div class="actions" style="justify-content:flex-start; margin-top: 8px;">
          <Can cap="order.write">
            <button
              v-if="row.status === 'created' && payingNo !== row.order_no"
              class="btn btn-sm"
              type="button"
              :disabled="busy === row.order_no"
              @click="openPay(row)"
            >去支付</button>
            <button
              v-if="row.status === 'created' && payingNo === row.order_no"
              class="btn btn-sm"
              type="button"
              :disabled="busy === row.order_no"
              @click="confirmPay(row)"
            >{{ busy === row.order_no ? '支付中…' : '确认支付' }}</button>
            <button
              v-if="row.status === 'created' && payingNo === row.order_no"
              class="btn secondary btn-sm"
              type="button"
              :disabled="busy === row.order_no"
              @click="payingNo = ''"
            >取消</button>
            <button
              v-if="row.status === 'created'"
              class="btn secondary btn-sm"
              type="button"
              :disabled="busy === row.order_no"
              @click="closeRow(row)"
            >关闭</button>
          </Can>
          <Can cap="payment.settle">
            <button
              v-if="!portal && row.status === 'created'"
              class="btn btn-sm"
              type="button"
              :disabled="busy === row.order_no"
              @click="confirmRow(row)"
            >补单</button>
          </Can>
          <Can cap="payment.refund">
            <button
              v-if="!portal && canRefund(row)"
              class="btn secondary btn-sm"
              type="button"
              :disabled="busy === row.order_no"
              @click="refundRow(row)"
            >退款</button>
          </Can>
          <router-link v-if="isResource(row) && (row.status === 'paid' || row.status === 'completed')" class="usage-link" to="/provisioning">查看开通</router-link>
          <router-link v-if="portal && row.status === 'completed' && isResource(row)" class="usage-link" to="/resources">我的资源</router-link>
        </div>
      </article>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { session } from '../auth'
import Can from '../components/Can.vue'
import CsvExportButton from '../components/CsvExportButton.vue'
import { dateTimeText, inclusiveWindow, overrideWindow } from '../export-range'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask: askConfirm } = useConfirm()
const toast = useToast()
const items = ref([])
const error = ref('')
const loading = ref(false)
const busy = ref('')
const payingNo = ref('')
const from = ref('')
const to = ref('')
const method = ref('wechat')
const methods = [
  { id: 'wechat', name: '微信支付', hint: '确认后模拟入账', mark: '微' },
  { id: 'alipay', name: '支付宝', hint: '确认后模拟入账', mark: '支' },
  { id: 'manual', name: '对公汇款', hint: '模拟到账，不产生真实汇款', mark: '公' },
]
const portal = computed(() => session.data_scope?.type === 'tenant')
const timeFiltered = computed(() => !!(from.value || to.value))
const emptyText = computed(() => {
  if (timeFiltered.value) return '这段时间没有订单。'
  return portal.value ? '还没有订单。到商品广场挑选商品，回到这里支付。' : '还没有可核对的订单。'
})
const createdCount = computed(() => items.value.filter((x) => x.status === 'created').length)
const completedSum = computed(() => items.value.filter((x) => x.status === 'completed').reduce((n, x) => n + Number(x.total_amount || 0), 0))

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return v || '0.0000'
}

function formatTime(iso) {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function statusLabel(s) {
  return { created: '待支付', paid: '已支付', completed: '已完成', closed: '已关闭' }[s] || s || '订单'
}

function skuOf(row) {
  const codes = (row.items || []).map((x) => x.sku_code).filter(Boolean)
  return codes.length ? codes.join(' + ') : 'BALANCE'
}

function purchaseLabel(row) {
  if (row.compose) return '自由搭配'
  if (!row.bundle_id) return ''
  const name = row.bundle_name || '套餐'
  return row.scenario_name ? `${name} · ${row.scenario_name}` : name
}

function isResource(row) {
  return (row.items || []).some((x) => x.sku_code && x.sku_code !== 'BALANCE')
}

function latestPayment(row) {
  const pays = row?.payments || []
  return pays.length ? pays[pays.length - 1] : null
}

function refundText(row) {
  const pay = latestPayment(row)
  const st = pay?.refund_status
  if (st === 'success' || pay?.status === 'REFUNDED') return '这笔付款已退回。'
  if (st === 'unsupported') return '资源单不支持退款。'
  if (st === 'pending') return '退款处理中。'
  if (st === 'failed') return '退款没有完成，可以再试一次。'
  return ''
}

function canRefund(row) {
  if (isResource(row)) return false
  if (row.status !== 'paid' && row.status !== 'completed') return false
  const pay = latestPayment(row)
  if (!pay || pay.refund_status === 'success' || pay.refund_status === 'unsupported' || pay.status === 'REFUNDED') return false
  return true
}

function toRFC3339(local) {
  if (!local) return ''
  const d = new Date(local)
  if (Number.isNaN(d.getTime())) return ''
  return d.toISOString()
}

function orderQuery() {
  const q = new URLSearchParams()
  q.set('page_size', '50')
  const start = toRFC3339(from.value)
  const end = toRFC3339(to.value)
  if (start) q.set('from', start)
  if (end) q.set('to', end)
  return q.toString()
}

// CSV export: one row per order (the line items are joined into 商品 / 数量,
// not exported one row each). Amounts are the server's exact decimal strings.
const exportColumns = [
  { title: '订单号', key: 'order_no' },
  { title: '租户', get: (r) => r.tenant_name || (r.tenant_id ? `#${r.tenant_id}` : '') },
  { title: '商品', get: (r) => skuOf(r) },
  { title: '数量', get: (r) => (r.items || []).map((x) => `${x.sku_code}×${x.quantity}`).join('；') },
  { title: '购买方式', get: (r) => purchaseLabel(r) },
  { title: '状态', get: (r) => statusLabel(r.status) },
  { title: '金额', key: 'total_amount' },
  { title: '币种', key: 'currency' },
  { title: '下单时间', get: (r) => dateTimeText(r.created_at) },
  { title: '支付时间', get: (r) => dateTimeText(r.paid_at) },
  { title: '完成时间', get: (r) => dateTimeText(r.completed_at) },
  { title: '关闭时间', get: (r) => dateTimeText(r.closed_at) },
]

// One page of the export: the time window chosen in the export panel (or, with
// no date there, the page's own 开始 / 结束). Orders read `to` as inclusive.
function fetchExportPage({ page: pageNo, pageSize: size, from, to }) {
  const q = new URLSearchParams(orderQuery())
  q.set('page', String(pageNo))
  q.set('page_size', String(size))
  overrideWindow(q, inclusiveWindow({ from, to }))
  return api.listOrders(q.toString())
}

function applyFilters() {
  reload()
}

function resetFilters() {
  from.value = ''
  to.value = ''
  reload()
}

async function reload() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listOrders(orderQuery())
    items.value = data.items || []
    if (payingNo.value && !items.value.some((x) => x.order_no === payingNo.value && x.status === 'created')) {
      payingNo.value = ''
    }
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

function openPay(row) {
  method.value = 'wechat'
  payingNo.value = row.order_no
}

async function confirmPay(row) {
  busy.value = row.order_no
  try {
    const out = await api.payOrder(row.order_no, { psp: method.value })
    payingNo.value = ''
    if (out.status === 'paid') toast.success(`${row.order_no} 已支付，资源会开始开通。`)
    else if (out.status === 'completed') toast.success(`${row.order_no} 已支付并完成。`)
    else toast.success(`${row.order_no} 已提交支付，到账后订单会自动更新。`)
    await reload()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

async function closeRow(row) {
  const ok = await askConfirm({
    level: 'danger',
    title: '关闭未支付订单',
    message: `订单 ${row.order_no}，金额 ${formatMoney(row.total_amount)}。`,
    impact: ['关闭后不能再支付，不能撤销', '客户需要重新下单'],
    expect: row.order_no,
    confirmText: '确认关闭',
  })
  if (!ok) return
  busy.value = row.order_no
  try {
    await api.closeOrder(row.order_no, { reason: 'closed_by_operator' })
    if (payingNo.value === row.order_no) payingNo.value = ''
    toast.success('已关闭')
    await reload()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

async function confirmRow(row) {
  const ok = await askConfirm({
    level: 'caution',
    title: '确认订单已到账',
    message: `订单 ${row.order_no}，金额 ${formatMoney(row.total_amount)}。`,
    impact: ['确认后按已收款处理，资源单会进入开通', '该操作会写入审计'],
    confirmText: '确认到账',
  })
  if (!ok) return
  busy.value = row.order_no
  try {
    const out = await api.confirmOrder(row.order_no)
    toast.success(out.status === 'created' ? `${row.order_no} 仍待支付` : `${row.order_no} 已补单`)
    await reload()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

async function refundRow(row) {
  const ok = await askConfirm({
    level: 'danger',
    title: '退回订单付款',
    message: `订单 ${row.order_no}，金额 ${formatMoney(row.total_amount)}。`,
    impact: ['这笔订单的付款会退回', '该操作会写入审计'],
    expect: row.order_no,
    confirmText: '确认退回',
  })
  if (!ok) return
  busy.value = row.order_no
  try {
    await api.refundOrder(row.order_no)
    toast.success(`${row.order_no} 已退回。`)
    await reload()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

onMounted(reload)
</script>

<style scoped>
.order-pay { margin-top: 10px; max-width: 28rem; }
</style>
