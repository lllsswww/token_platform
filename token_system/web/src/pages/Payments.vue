<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">支付单</div>
      <div class="hero-money">{{ items.length }}</div>
      <p v-if="!portal" class="muted tiny">对账：单号、渠道、状态、回调时间。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">{{ portal ? '待支付' : '待支付 / 支付中' }}</div>
      <div class="hero-money">{{ openCount }}</div>
      <p v-if="!portal" class="muted tiny">超时未回调可补单查 PSP。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">已结算</div>
      <div class="hero-money">{{ paidCount }}</div>
      <p v-if="!portal" class="muted tiny">重复回调不重复入账。</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <form class="filter-board" @submit.prevent="reload">
      <label v-if="canPickTenant">
        租户
        <TenantSelect v-model="filters.tenant_id" :tenants="tenants" clearable empty-label="全部租户" placeholder="全部租户" />
      </label>
      <label>
        PSP
        <select v-model="filters.psp">
          <option value="">全部</option>
          <option value="wechat">微信</option>
          <option value="alipay">支付宝</option>
          <option value="manual">人工</option>
        </select>
      </label>
      <label>
        状态
        <select v-model="filters.status">
          <option value="">全部</option>
          <option value="CREATED">已创建</option>
          <option value="PAYING">支付中</option>
          <option value="PAID">已支付</option>
          <option value="REFUNDED">已退款</option>
        </select>
      </label>
      <div class="filter-actions">
        <button class="btn" type="submit" :disabled="loading">筛选</button>
      </div>
    </form>

    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>payment_no</th>
            <th>关联</th>
            <th>PSP</th>
            <th class="num">金额</th>
            <th>状态</th>
            <th>回调时间</th>
            <th>退款</th>
            <th v-if="canConfirm || canRefund">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!loading && items.length === 0">
            <td :colspan="canConfirm || canRefund ? 8 : 7" class="muted">还没有支付单。</td>
          </tr>
          <tr v-for="row in items" :key="row.payment_no">
            <td class="mono">{{ row.payment_no }}</td>
            <td class="tiny">
              <div v-if="row.recharge_no" class="mono">充值 {{ row.recharge_no }}</div>
              <div v-if="row.order_no" class="mono">订单 {{ row.order_no }}</div>
              <div v-if="row.bill_no" class="mono">账单 {{ row.bill_no }}</div>
            </td>
            <td>{{ pspLabel(row.psp) }}</td>
            <td class="num money">{{ formatMoney(row.amount) }} {{ row.currency }}</td>
            <td><span class="badge" :class="statusClass(row.status)">{{ row.status }}</span></td>
            <td class="muted tiny">{{ formatTime(row.callback_at) }}</td>
            <td class="tiny">{{ row.refund_status || '—' }}</td>
            <td v-if="canConfirm || canRefund">
              <Can cap="payment.settle">
                <button
                  v-if="row.status === 'CREATED' || row.status === 'PAYING'"
                  class="btn btn-sm"
                  type="button"
                  :disabled="busy === row.payment_no"
                  @click="syncRow(row)"
                >补单</button>
                <button
                  v-if="(row.status === 'CREATED' || row.status === 'PAYING') && row.psp !== 'manual'"
                  class="btn secondary btn-sm"
                  type="button"
                  :disabled="busy === row.payment_no"
                  @click="sandboxRow(row)"
                >沙箱支付</button>
              </Can>
              <Can cap="payment.refund">
                <button
                  v-if="row.status === 'PAID' && row.refund_status !== 'unsupported'"
                  class="btn secondary btn-sm"
                  type="button"
                  :disabled="busy === row.payment_no"
                  @click="refundRow(row)"
                >退款</button>
              </Can>
              <span v-if="row.refund_status === 'unsupported'" class="muted tiny">资源单不退</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, isTenantScope, session } from '../auth'
import Can from '../components/Can.vue'
import TenantSelect from '../components/TenantSelect.vue'

const items = ref([])
const tenants = ref([])
const error = ref('')
const notice = ref('')
const loading = ref(false)
const busy = ref('')
const filters = reactive({ tenant_id: '', psp: '', status: '' })

const portal = computed(() => isTenantScope())
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const canConfirm = computed(() => hasCap('payment.settle'))
const canRefund = computed(() => hasCap('payment.refund'))
const openCount = computed(() => items.value.filter((x) => x.status === 'CREATED' || x.status === 'PAYING').length)
const paidCount = computed(() => items.value.filter((x) => x.status === 'PAID' || x.settled).length)

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return v || '0.0000'
}

function formatTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function pspLabel(p) {
  if (p === 'alipay') return '支付宝'
  if (p === 'manual') return '人工'
  if (p === 'wechat') return '微信'
  return p || '—'
}

function statusClass(s) {
  if (s === 'PAID') return 'on'
  if (s === 'REFUNDED' || s === 'FAILED') return 'danger-badge'
  return 'warn'
}

function query() {
  const q = new URLSearchParams()
  if (filters.tenant_id) q.set('tenant_id', filters.tenant_id)
  if (filters.psp) q.set('psp', filters.psp)
  if (filters.status) q.set('status', filters.status)
  q.set('page_size', '50')
  return q.toString()
}

async function reload() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listPayments(query())
    items.value = data.items || []
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

async function sandboxRow(row) {
  busy.value = row.payment_no
  error.value = ''
  notice.value = ''
  try {
    const out = await api.sandboxPay(row.payment_no)
    notice.value = out.settled || out.status === 'PAID'
      ? `沙箱已付 ${row.payment_no}。充值入账，资源单开始开通，后付账单销账。`
      : `${row.payment_no} 仍待支付`
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function syncRow(row) {
  busy.value = row.payment_no
  error.value = ''
  notice.value = ''
  try {
    const out = await api.syncPayment(row.payment_no)
    notice.value = out.settled || out.status === 'PAID' ? `已入账 ${row.payment_no}` : `${row.payment_no} 仍待支付`
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function refundRow(row) {
  if (!window.confirm(`原路退回 ${row.payment_no}？资源单会标 unsupported。`)) return
  busy.value = row.payment_no
  error.value = ''
  try {
    await api.refundPayment(row.payment_no)
    notice.value = `已退款 ${row.payment_no}，流水类型 REFUND。`
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

onMounted(async () => {
  if (hasCap('tenant.read')) {
    try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
  }
  await reload()
})
</script>
