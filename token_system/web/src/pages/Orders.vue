<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">预付订单</div>
      <div class="hero-money">{{ items.length }}</div>
      <p class="muted tiny">可买预付余额，也可从目录下单 GPU / Token SKU。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">待支付</div>
      <div class="hero-money">{{ createdCount }}</div>
      <p class="muted tiny">资源单确认支付后进入开通；预付余额会立即入账完成。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">已完成金额</div>
      <div class="hero-money amt-available">{{ formatMoney(completedSum) }}</div>
      <p class="muted tiny">资源单会订阅 OrderPaid 并自动开通。</p>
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
            <TenantSelect v-model="form.tenant_id" :tenants="tenants" required placeholder="选择下单租户" />
          </div>
          <div>
            <label>预付金额</label>
            <input v-model="form.amount" required inputmode="decimal" placeholder="例如 50.00" />
          </div>
          <div>
            <label>支付渠道</label>
            <SearchSelect
              v-model="form.psp"
              :options="pspOptions"
              required
              placeholder="选择支付渠道"
              search-placeholder="搜索微信 / 支付宝 / 人工"
            />
          </div>
        </div>
        <p class="muted tiny" style="margin-top:10px;">默认商品仍是预付余额。GPU / 套餐请到<a href="/catalog">目录</a>下单。微信/支付宝点「去支付」后须再点「沙箱支付」才会变成已付；人工渠道可直接「确认支付」。</p>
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
            <div class="muted tiny" v-if="isResource(row)">资源单：支付后开通，成功才标记完成。</div>
          </div>
          <div class="order-amount">
            <div class="stat-kicker">应付</div>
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
        <div class="actions" style="justify-content:flex-start; margin-top: 8px;">
          <Can cap="order.write">
            <button
              v-if="row.status === 'created'"
              class="btn btn-sm"
              type="button"
              :disabled="busy === row.order_no"
              @click="payRow(row)"
            >去支付</button>
          </Can>
          <Can cap="recharge.confirm">
            <button
              v-if="row.status === 'created'"
              class="btn btn-sm"
              type="button"
              :disabled="busy === row.order_no"
              @click="confirmRow(row)"
            >{{ isResource(row) ? '确认支付并开通' : '确认支付并入账' }}</button>
            <button
              v-if="row.status === 'created'"
              class="btn secondary btn-sm"
              type="button"
              :disabled="busy === row.order_no"
              @click="sandboxRow(row)"
            >沙箱支付</button>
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
          <router-link v-if="isResource(row) && (row.status === 'paid' || row.status === 'completed')" class="usage-link" to="/provisioning">查看开通</router-link>
          <router-link v-if="row.status === 'completed' && isResource(row)" class="usage-link" to="/resources">我的资源</router-link>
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
import TenantSelect from '../components/TenantSelect.vue'
import SearchSelect from '../components/SearchSelect.vue'
import { PSP_OPTIONS } from '../psp-options'

const items = ref([])
const tenants = ref([])
const error = ref('')
const notice = ref('')
const loading = ref(false)
const saving = ref(false)
const busy = ref('')
const form = reactive({ tenant_id: '', amount: '', psp: 'wechat' })
const pspOptions = PSP_OPTIONS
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
  const codes = (row.items || []).map((x) => x.sku_code).filter(Boolean)
  return codes.length ? codes.join(' + ') : 'BALANCE'
}

function isResource(row) {
  return (row.items || []).some((x) => x.sku_code && x.sku_code !== 'BALANCE')
}

function latestPayment(row) {
  const pays = row?.payments || []
  return pays.length ? pays[pays.length - 1] : null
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

async function payRow(row) {
  busy.value = row.order_no
  error.value = ''
  notice.value = ''
  try {
    const out = await api.payOrder(row.order_no, { psp: form.psp || 'wechat' })
    const pay = (out.payments || []).slice(-1)[0]
    notice.value = pay?.pay_url
      ? `已下单支付 ${pay.payment_no}，请打开支付链接或到支付单页补单。`
      : `已创建支付单 ${pay?.payment_no || out.order_no}`
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function confirmRow(row) {
    if (isResource(row)) {
      if (!window.confirm(`确认订单 ${row.order_no} 已支付 ${formatMoney(row.total_amount)}？确认后开始开通，包月费用从余额扣，失败会回滚。`)) return
    } else if (!window.confirm(`确认订单 ${row.order_no} 已支付 ${formatMoney(row.total_amount)}？确认后立即入账。`)) return
    busy.value = row.order_no
    error.value = ''
    notice.value = ''
    try {
      const out = await api.confirmOrder(row.order_no)
      if (out.status === 'created') {
        error.value = '微信/支付宝还没到账，补单不会改成已付。请点「沙箱支付」，或先选人工再确认。'
        await reload()
        return
      }
      notice.value = isResource(out) || isResource(row)
        ? '已支付，正在开通。失败原因请看开通页。'
        : '已支付并入账，订单完成。'
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function sandboxRow(row) {
  busy.value = row.order_no
  error.value = ''
  notice.value = ''
  try {
    let detail = row.payments?.length ? row : await api.getOrder(row.order_no)
    let pay = latestPayment(detail)
    if (!pay || pay.status === 'PAID') {
      detail = await api.payOrder(row.order_no, { psp: form.psp || 'wechat' })
      pay = latestPayment(detail)
    }
    if (!pay?.payment_no) {
      error.value = '没有支付单'
      return
    }
    if ((pay.psp || '') === 'manual') {
      const out = await api.confirmOrder(row.order_no)
      notice.value = isResource(out) || isResource(row)
        ? '已支付，正在开通。'
        : '已支付并入账。'
    } else {
      const out = await api.sandboxPay(pay.payment_no)
      const paid = out.settled || out.status === 'PAID'
      notice.value = paid
        ? (isResource(row) ? `沙箱已付 ${pay.payment_no}，正在开通。` : `沙箱已付 ${pay.payment_no}，已入账。`)
        : `${pay.payment_no} 仍待支付`
    }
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
