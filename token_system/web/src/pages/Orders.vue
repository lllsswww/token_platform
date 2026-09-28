<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">商品订单</div>
      <div class="hero-money">{{ items.length }}</div>
      <p class="muted tiny">{{ portal ? '从目录或套餐下单。预付入账请到充值页。' : '只核对，不能代客下单。' }}</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">待支付</div>
      <div class="hero-money">{{ createdCount }}</div>
      <p class="muted tiny">发起支付后到支付单页结清。结清后资源单进入开通。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">已完成金额</div>
      <div class="hero-money amt-available">{{ formatMoney(completedSum) }}</div>
      <p class="muted tiny">开通成功后订单自动完成。失败留在已支付，到开通页重试。</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <p v-if="portal" class="muted tiny">商品在<router-link to="/catalog">目录</router-link>或<router-link to="/bundles">套餐</router-link>里下单。支付单和开通可以在这里打开。</p>
    <p v-else class="muted tiny">这里只核对订单。下单、支付和关闭在客户侧完成。支付单状态在<router-link to="/payments">支付单</router-link>，开通状态在<router-link to="/provisioning">开通</router-link>。</p>

    <div class="order-list">
      <article v-if="!loading && items.length === 0" class="empty-board" style="padding: 28px 8px;">
        <p class="lead">{{ portal ? '还没有订单。到目录选择 SKU 下单，支付在支付单页结清。' : '还没有可核对的订单。' }}</p>
      </article>
      <article v-for="row in items" :key="row.order_no" class="order-card">
        <header class="order-card-head">
          <div>
            <div class="account-name">{{ row.tenant_name || ('租户 #' + row.tenant_id) }}</div>
            <div class="muted tiny mono">{{ row.order_no }} · {{ skuOf(row) }}</div>
            <div class="muted tiny" v-if="isResource(row)">资源单：支付结清后开通，成功后自动完成。</div>
            <div class="muted tiny" v-else>历史预付订单。新的入账请走充值。</div>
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
            <button
              v-if="row.status === 'created'"
              class="btn secondary btn-sm"
              type="button"
              :disabled="busy === row.order_no"
              @click="closeRow(row)"
            >关闭</button>
          </Can>
          <router-link v-if="latestPayment(row)" class="usage-link" to="/payments">支付单 {{ latestPayment(row).payment_no }}</router-link>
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

const items = ref([])
const error = ref('')
const notice = ref('')
const loading = ref(false)
const busy = ref('')
const portal = computed(() => session.data_scope?.type === 'tenant')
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

async function payRow(row) {
  busy.value = row.order_no
  error.value = ''
  notice.value = ''
  try {
    const out = await api.payOrder(row.order_no, { psp: 'wechat' })
    const pay = (out.payments || []).slice(-1)[0]
    notice.value = pay?.payment_no
      ? `已创建支付单 ${pay.payment_no}。到支付单页补单或沙箱支付后才会开通。`
      : `已创建支付单 ${out.order_no}`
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

onMounted(reload)
</script>
