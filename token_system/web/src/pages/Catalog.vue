<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">在售 SKU</div>
      <div class="hero-money">{{ onSale.length }}</div>
      <p class="muted tiny">目录只展示生效价。改价去价格页发新版本，不在这里手填单价。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">类型</div>
      <div class="hero-money">{{ types.length }}</div>
      <p class="muted tiny">至少包含 Token 与 GPU；存储和网络是占位规格。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">绑定规则</div>
      <div class="hero-money">{{ hintCount }}</div>
      <p class="muted tiny">GPU 必须绑定网络和存储。规则来自配置表，不是按客户写死。</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div class="toolbar">
      <label class="inline-filter">
        类型
        <select v-model="typeFilter">
          <option value="">全部</option>
          <option value="token">Token</option>
          <option value="compute">GPU</option>
          <option value="storage">存储</option>
          <option value="network">网络</option>
        </select>
      </label>
      <label class="inline-filter grow">
        搜索
        <input v-model="keyword" placeholder="名称或 sku_code" autocomplete="off" />
      </label>
      <router-link class="usage-link" to="/prices">价格版本</router-link>
      <router-link class="usage-link" to="/bundles">套餐</router-link>
    </div>
    <div v-if="!filtered.length" class="empty-board" style="padding:28px 8px;">
      <p class="lead">还没有可售 SKU。启动控制面后会预置 Token 与 GPU；也可以到价格页发布对应 sku_code。</p>
    </div>
    <div class="sku-grid">
      <article v-for="item in filtered" :key="item.id" class="sku-card" :class="{ off: item.status !== 'on_sale' }">
        <header class="sku-card-head">
          <div>
            <div class="sku-type">{{ typeLabel(item.resource_type) }}</div>
            <div class="account-name">{{ item.name }}</div>
            <div class="muted tiny mono">{{ item.sku_code }} · {{ billLabel(item.billing_mode) }}</div>
          </div>
          <span class="badge" :class="item.status === 'on_sale' ? 'tone-available' : 'off'">
            {{ item.status === 'on_sale' ? '在售' : '已下架' }}
          </span>
        </header>
        <div class="sku-price">
          <span class="cur">{{ item.price?.currency || 'CNY' }}</span>
          {{ priceText(item) }}
          <span class="unit">{{ priceUnit(item) }}</span>
        </div>
        <p class="muted tiny">{{ item.price?.price_hint || '尚未发布价格' }}</p>
        <div v-if="item.inventory && !item.inventory.unlimited" class="muted tiny">
          库存 {{ item.inventory.available }} / {{ item.inventory.capacity }}
          <div class="meter" :class="{ warn: item.inventory.available <= 1 }">
            <span :style="{ width: invPct(item) + '%' }"></span>
          </div>
        </div>
        <div v-for="h in item.bind_hints" :key="h.target_sku_code + h.relation" class="hint-chip">{{ h.hint }}</div>
        <div class="actions" style="margin-top:auto; justify-content:flex-start;">
          <Can cap="order.write">
            <button
              class="btn btn-sm"
              type="button"
              :disabled="item.status !== 'on_sale'"
              @click="openCheckout(item)"
            >立即下单</button>
          </Can>
          <Can cap="sku.write">
            <button class="btn link" type="button" @click="toggleShelf(item)">
              {{ item.status === 'on_sale' ? '下架' : '重新上架' }}
            </button>
          </Can>
          <Can cap="price.publish">
            <router-link class="usage-link" to="/prices">改价</router-link>
          </Can>
        </div>
      </article>
    </div>
  </section>

  <div v-if="checkout" class="checkout-mask" @click.self="checkout = null">
    <section class="card checkout-panel">
      <h2 class="section-label" style="margin-top:0;">确认开通清单</h2>
      <p class="muted tiny">按量 SKU 开通款为 0，之后按用量扣费。包月规格会从账户余额扣除。必须绑定的网络/存储会自动加入。</p>
      <div v-if="canPickTenant" style="margin:12px 0;">
        <label>开通到哪个租户</label>
        <select v-model="checkoutTenant" required>
          <option value="" disabled>选择租户</option>
          <option v-for="t in tenants" :key="t.id" :value="String(t.id)">{{ t.name }}</option>
        </select>
      </div>
      <div v-if="previewError" class="alert err">{{ previewError }}</div>
      <ul v-else class="step-list" style="margin:12px 0;">
        <li v-for="row in preview" :key="row.sku_code">
          <strong>{{ row.name || row.sku_code }}</strong>
          <span v-if="row.auto_bound" class="badge warn" style="margin-left:8px;">自动绑定</span>
          <p class="muted tiny">{{ typeLabel(row.resource_type) }} · {{ row.billing_mode === 'subscription' ? '包月' : '按量' }} · {{ formatMoney(row.amount || 0) }}</p>
        </li>
      </ul>
      <div class="sku-price" style="font-size:22px;">应付 {{ formatMoney(previewTotal) }}</div>
      <p class="muted tiny">确认后仍需到订单页完成支付，才会真正开通。</p>
      <div class="actions" style="margin-top:16px;">
        <button class="btn secondary" type="button" @click="checkout = null">返回</button>
        <button class="btn" type="button" :disabled="!!previewError || submitting" @click="placeOrder">创建订单</button>
      </div>
    </section>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'

const router = useRouter()
const items = ref([])
const tenants = ref([])
const error = ref('')
const notice = ref('')
const typeFilter = ref('')
const keyword = ref('')
const checkout = ref(null)
const checkoutTenant = ref('')
const preview = ref([])
const previewError = ref('')
const submitting = ref(false)
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')

const filtered = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  return items.value.filter((x) => {
    if (typeFilter.value && x.resource_type !== typeFilter.value) return false
    if (!q) return true
    return String(x.name || '').toLowerCase().includes(q) || String(x.sku_code || '').toLowerCase().includes(q)
  })
})
const onSale = computed(() => items.value.filter((x) => x.status === 'on_sale'))
const types = computed(() => [...new Set(items.value.map((x) => x.resource_type))])
const hintCount = computed(() => items.value.reduce((n, x) => n + (x.bind_hints?.length || 0), 0))
const previewTotal = computed(() => preview.value.reduce((n, x) => n + Number(x.amount || 0), 0))

function typeLabel(t) {
  return { token: 'Token', compute: 'GPU', storage: '存储', network: '网络' }[t] || t
}
function billLabel(t) {
  return t === 'subscription' ? '包月按规格' : '按量'
}
function formatMoney(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return '—'
  if (n === 0) return '0.00'
  if (n >= 1) return n.toFixed(2)
  return n.toFixed(4)
}
function priceText(item) {
  const p = item.price || {}
  if (!p.has_published) return '待发布'
  if (item.billing_mode === 'metered' && Number(p.unit_price || 0) > 0) return formatMoney(p.unit_price)
  if (item.resource_type === 'token') return `${formatMoney(p.input_price)} / ${formatMoney(p.output_price)}`
  if (Number(p.unit_price || 0) > 0) return formatMoney(p.unit_price)
  return '按量计费'
}
function priceUnit(item) {
  if (!item.price?.has_published) return ''
  if (item.resource_type === 'token') return '/ 1K tokens'
  if (item.billing_mode === 'subscription') return '/ 月'
  if (item.resource_type === 'compute') return '/ GPU·秒'
  return ''
}
function invPct(item) {
  const cap = item.inventory?.capacity || 0
  if (!cap) return 0
  return Math.max(4, Math.round((item.inventory.available / cap) * 100))
}

function tenantId() {
  if (checkoutTenant.value) return Number(checkoutTenant.value)
  return session.data_scope?.tenant_id || Number(tenants.value[0]?.id || 0)
}

async function reload() {
  error.value = ''
  try {
    const data = await api.listSKUs()
    items.value = data.items || []
  } catch (e) {
    error.value = e.message
  }
}

async function openCheckout(item) {
  checkout.value = item
  preview.value = []
  previewError.value = ''
  if (canPickTenant.value && !checkoutTenant.value && tenants.value[0]) {
    checkoutTenant.value = String(tenants.value[0].id)
  }
  try {
    const data = await api.previewPlan(`sku_code=${encodeURIComponent(item.sku_code)}`)
    preview.value = data.items || []
  } catch (e) {
    previewError.value = e.message
  }
}

async function placeOrder() {
  const tenant_id = tenantId()
  if (!tenant_id) {
    previewError.value = '请选择要开通的租户。'
    return
  }
  submitting.value = true
  previewError.value = ''
  try {
    const row = await api.createOrder({ tenant_id, sku_code: checkout.value.sku_code })
    notice.value = `已创建 ${row.order_no}。去订单页确认支付后才会开通。`
    checkout.value = null
    router.push('/orders')
  } catch (e) {
    previewError.value = e.message
  } finally {
    submitting.value = false
  }
}

async function toggleShelf(item) {
  error.value = ''
  try {
    await api.updateSKU(item.id, {
      sku_code: item.sku_code,
      name: item.name,
      resource_type: item.resource_type,
      delivery_mode: item.delivery_mode,
      billing_mode: item.billing_mode,
      spec: item.spec,
      status: item.status === 'on_sale' ? 'off_sale' : 'on_sale',
    })
    notice.value = item.status === 'on_sale' ? '已下架' : '已重新上架'
    await reload()
  } catch (e) {
    error.value = e.message
  }
}

onMounted(async () => {
  if (hasCap('tenant.read')) {
    try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
  }
  await reload()
})
</script>
