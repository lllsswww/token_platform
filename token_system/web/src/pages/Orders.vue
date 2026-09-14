<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">预付订单</div>
      <div class="hero-money">{{ items.length }}</div>
      <p class="muted tiny">本阶段只卖预付余额，SKU 固定为 BALANCE。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">待支付</div>
      <div class="hero-money">{{ createdCount }}</div>
      <p class="muted tiny">确认支付后入账，不会开通 GPU。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">已完成金额</div>
      <div class="hero-money amt-available">{{ formatMoney(completedSum) }}</div>
      <p class="muted tiny">支付成功会发出 OrderPaid，给以后的开通编排订阅。</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <Can cap="order.write">
      <form class="inset-form" @submit.prevent="create">
        <div class="grid2">
          <div v-if="canPickTenant">
            <label>租户</label>
            <select v-model="form.tenant_id" required>
              <option value="" disabled>选择下单租户</option>
              <option v-for="t in tenants" :key="t.id" :value="String(t.id)">{{ t.name }}</option>
            </select>
          </div>
          <div>
            <label>预付金额</label>
            <input v-model="form.amount" required inputmode="decimal" placeholder="例如 50.00" />
          </div>
        </div>
        <p class="muted tiny" style="margin-top:10px;">商品是预付余额，不是套餐。支付走人工确认，和充值同一套 PaymentProvider。</p>
        <div class="actions" style="margin-top: 14px;">
          <button class="btn" type="submit" :disabled="saving">创建订单</button>
        </div>
      </form>
    </Can>

    <div class="order-list">
      <article v-if="!loading && items.length === 0" class="empty-board" style="padding: 28px 8px;">
        <p class="lead">还没有订单。创建一笔预付余额后，确认支付就会增加可用余额。</p>
      </article>
      <article v-for="row in items" :key="row.order_no" class="order-card">
        <header class="order-card-head">
          <div>
            <div class="account-name">{{ row.tenant_name || ('租户 #' + row.tenant_id) }}</div>
            <div class="muted tiny mono">{{ row.order_no }} · {{ skuOf(row) }}</div>
          </div>
          <div class="order-amount">
            <div class="stat-kicker">应付</div>
            <div class="stat-value money">{{ formatMoney(row.total_amount) }}</div>
          </div>
        </header>
        <ol class="timeline">
          <li v-for="step in row.timeline" :key="step.key" :class="{ done: step.done }">
            <span class="timeline-dot"></span>
            <div>
              <strong>{{ step.label }}</strong>
              <span class="muted tiny">{{ step.at ? formatTime(step.at) : '未到达' }}</span>
            </div>
          </li>
        </ol>
        <div class="actions" style="justify-content:flex-start; margin-top: 8px;">
          <Can cap="recharge.confirm">
            <button
              v-if="row.status === 'created'"
              class="btn btn-sm"
              type="button"
              :disabled="busy === row.order_no"
              @click="confirmRow(row)"
            >确认支付并入账</button>
          </Can>
          <Can cap="order.write">
            <button
              v-if="row.status === 'created'"
              class="btn secondary btn-sm"
              type="button"
              :disabled="busy === row.order_no"
              @click="closeRow(row)"
            >关闭</button>
            <button
              v-if="row.status === 'paid'"
              class="btn btn-sm"
              type="button"
              :disabled="busy === row.order_no"
              @click="completeRow(row)"
            >标记完成</button>
          </Can>
        </div>
      </article>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'

const items = ref([])
const tenants = ref([])
const error = ref('')
const notice = ref('')
const loading = ref(false)
const saving = ref(false)
const busy = ref('')
const form = reactive({ tenant_id: '', amount: '' })
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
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

function skuOf(row) {
  return row.items?.[0]?.sku_code || 'BALANCE'
}

async function reload() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listOrders('page_size=50')
    items.value = data.items || []
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

async function create() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const tenantId = Number(form.tenant_id || session.data_scope?.tenant_id)
    const row = await api.createOrder({ tenant_id: tenantId, amount: form.amount, sku_code: 'BALANCE' })
    form.amount = ''
    notice.value = `已创建 ${row.order_no}`
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function confirmRow(row) {
  if (!window.confirm(`确认订单 ${row.order_no} 已支付 ${formatMoney(row.total_amount)}？确认后立即入账。`)) return
  busy.value = row.order_no
  error.value = ''
  notice.value = ''
  try {
    await api.confirmOrder(row.order_no)
    notice.value = '已支付并入账，订单完成。'
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function completeRow(row) {
  busy.value = row.order_no
  error.value = ''
  try {
    await api.completeOrder(row.order_no)
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function closeRow(row) {
  if (!window.confirm(`关闭未支付订单 ${row.order_no}？`)) return
  busy.value = row.order_no
  error.value = ''
  try {
    await api.closeOrder(row.order_no, { reason: 'closed_by_operator' })
    notice.value = '已关闭'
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
