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
      <p class="muted tiny">在售商品必须关联模型、算力资源池，或明确的容量与带宽。</p>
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
      <Can cap="sku.write">
        <button class="btn" type="button" @click="startCreate">新建 SKU</button>
      </Can>
      <label v-if="!portal" class="inline-filter">
        状态
        <select v-model="shelfFilter">
          <option value="on_sale">在售</option>
          <option value="off_sale">已下架{{ offSale.length ? `（${offSale.length}）` : '' }}</option>
        </select>
      </label>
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
      <router-link v-if="!portal" class="usage-link" to="/prices">价格版本</router-link>
      <router-link class="usage-link" to="/bundles">套餐</router-link>
    </div>
    <form v-if="editing" class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>名称</label>
          <input v-model="form.name" required placeholder="GPU H100 实例" />
        </div>
        <div>
          <label>SKU 编码</label>
          <input v-model="form.sku_code" required placeholder="sku-gpu-h100" autocomplete="off" :disabled="!!form.id" />
        </div>
        <div>
          <label>类型</label>
          <select v-model="form.resource_type" :disabled="form.lockShape" @change="onTypeChange">
            <option value="token">Token</option>
            <option value="compute">GPU</option>
            <option value="storage">存储</option>
            <option value="network">网络</option>
          </select>
        </div>
        <div>
          <label>计费</label>
          <select v-model="form.billing_mode" :disabled="form.lockShape" @change="onBillChange">
            <option v-if="form.resource_type === 'token' || form.resource_type === 'compute'" value="metered">按量</option>
            <option value="subscription">包月</option>
          </select>
        </div>
        <div>
          <label>计费单位</label>
          <select v-model="form.bill_unit">
            <option v-for="u in unitChoices" :key="u.value" :value="u.value">{{ u.label }}</option>
          </select>
        </div>
        <div>
          <label>交付</label>
          <input :value="form.resource_type === 'token' ? '权益开通' : '开通实例'" disabled />
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="on_sale">在售</option>
            <option value="off_sale">下架</option>
          </select>
        </div>
        <div>
          <label>可售对象</label>
          <select v-model="form.audience">
            <option value="all">企业和个人</option>
            <option value="enterprise">仅企业</option>
            <option value="personal">仅个人</option>
          </select>
        </div>
        <div v-if="form.resource_type === 'token' || form.resource_type === 'compute'" style="grid-column: 1 / -1;">
          <label>关联模型</label>
          <SearchSelect
            v-model="form.public_model"
            :options="modelOptions"
            :required="form.status === 'on_sale'"
            placeholder="选择已启用路由上的模型"
            search-placeholder="搜索模型"
          />
          <p class="muted tiny" style="margin-top:6px;">
            必须是路由页里已启用的模型。
            <router-link class="usage-link" to="/routes">去配置路由</router-link>
          </p>
        </div>
        <div v-if="form.resource_type === 'token'" style="grid-column: 1 / -1;">
          <label class="inline-filter">
            <input v-model="form.enforce_models" type="checkbox" />
            购买后只允许调用这个模型
          </label>
        </div>
        <div v-if="form.resource_type === 'compute'">
          <label>算力资源池</label>
          <SearchSelect
            v-model="form.pool_id"
            :options="poolOptions"
            :required="form.status === 'on_sale'"
            placeholder="选择启用中的资源池"
            search-placeholder="搜索资源池"
          />
        </div>
        <div v-if="form.resource_type === 'compute'">
          <label>GPU 数量</label>
          <input v-model.number="form.gpu_count" type="number" min="1" step="1" required />
          <p class="muted tiny" style="margin-top:6px;">
            卡型和上限跟资源池走，不能手填一套对不上的规格。
            <router-link class="usage-link" to="/compute/pools">去看资源池</router-link>
          </p>
        </div>
        <div v-if="form.resource_type === 'storage'">
          <label>容量（GB）</label>
          <input v-model.number="form.capacity_gb" type="number" min="1" step="1" required />
        </div>
        <div v-if="form.resource_type === 'network'">
          <label>带宽（Mbps）</label>
          <input v-model.number="form.bandwidth_mbps" type="number" min="1" step="1" required />
        </div>
        <div v-if="form.resource_type === 'storage' || form.resource_type === 'network'">
          <label>可售库存</label>
          <input v-model.number="form.stock" type="number" min="0" step="1" required />
        </div>
        <div v-if="form.resource_type === 'storage' || form.resource_type === 'network'">
          <label class="inline-filter">
            <input v-model="form.delivery_ready" type="checkbox" />
            交付就绪（可下单）
          </label>
          <p class="muted tiny" style="margin-top:6px;">存储/网络仍为 Fake Provider 时默认不可下单；仅平台确认真实交付后再勾选。</p>
        </div>
      </div>
      <p class="muted tiny" style="margin-top:10px;">{{ linkHint }} 单价不在这里填。保存后到价格页用同一个 sku_code 发布版本，目录才会显示生效价。</p>
      <div class="actions" style="margin-top:14px;">
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>
    <div v-if="!filtered.length" class="empty-board" style="padding:28px 8px;">
      <p class="lead">{{ emptyText }}</p>
    </div>
    <div class="sku-grid">
      <article v-for="item in filtered" :key="item.id" class="sku-card" :class="{ off: item.status !== 'on_sale' }">
        <header class="sku-card-head">
          <div>
            <div class="sku-type">{{ typeLabel(item.resource_type) }}</div>
            <div class="account-name">{{ item.name }}</div>
            <div class="muted tiny mono">{{ item.sku_code }} · {{ billLabel(item.billing_mode) }}</div>
            <div class="tiny" :class="bindingOk(item) ? 'muted' : ''">
              {{ bindingLabel(item) }}
              <span v-if="item.status === 'on_sale' && !bindingOk(item)" class="badge warn">关联不完整</span>
            </div>
          </div>
          <div style="display:flex; flex-direction:column; align-items:flex-end; gap:6px;">
            <span class="badge" :class="item.status === 'on_sale' ? 'tone-available' : 'off'">
              {{ item.status === 'on_sale' ? '在售' : '已下架' }}
            </span>
            <span v-if="!item.delivery_ready" class="badge warn">假交付·不可下单</span>
          </div>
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
        <p v-if="orderBlock(item)" class="tiny danger-text">{{ orderBlock(item) }}</p>
        <div class="actions" style="margin-top:auto; justify-content:flex-start;">
          <Can cap="order.write">
            <button
              v-if="item.status === 'on_sale'"
              class="btn btn-sm"
              type="button"
              :disabled="!!orderBlock(item)"
              @click="openCheckout(item)"
            >立即下单</button>
          </Can>
          <Can cap="sku.write">
            <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
            <button class="btn link" type="button" @click="toggleShelf(item)">
              {{ item.status === 'on_sale' ? '下架' : '重新上架' }}
            </button>
            <button v-if="item.deletable" class="btn link" type="button" @click="remove(item)">删除</button>
            <span v-else-if="item.refs?.live" class="muted tiny">仍有开通实例，不能删除</span>
            <span v-else class="muted tiny">先从套餐或绑定规则里去掉</span>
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
      <p class="muted tiny">按量 SKU 开通款为 0，之后按用量扣费。包月开通费含在应付金额里：支付后入账，开通时扣回同一笔，不会再从原有余额扣一次。必须绑定的网络/存储会自动加入。</p>
      <div v-if="canPickTenant" style="margin:12px 0;">
        <label>开通到哪个租户</label>
        <TenantSelect v-model="checkoutTenant" :tenants="tenants" required placeholder="选择租户" />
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
      <p class="muted tiny">确认后生成订单。支付和关闭在订单页完成，支付成功后才会开通。</p>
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
import SearchSelect from '../components/SearchSelect.vue'
import TenantSelect from '../components/TenantSelect.vue'
import { BILL_UNITS, billUnitLabel, defaultBillUnit } from '../bill-unit'
import { toMillionPrice } from '../token-price'

const router = useRouter()
const items = ref([])
const tenants = ref([])
const error = ref('')
const notice = ref('')
const typeFilter = ref('')
const shelfFilter = ref('on_sale')
const keyword = ref('')
const checkout = ref(null)
const checkoutTenant = ref('')
const preview = ref([])
const previewError = ref('')
const submitting = ref(false)
const editing = ref(false)
const saving = ref(false)
const portal = computed(() => session.data_scope?.type === 'tenant')
const canPickTenant = computed(() => hasCap('tenant.read') && !portal.value)

const targets = ref({ models: [], pools: [] })
const targetsLoaded = ref(false)

function emptyForm() {
  return {
    id: 0,
    sku_code: '',
    name: '',
    resource_type: 'compute',
    billing_mode: 'metered',
    bill_unit: 'gpu_second',
    delivery_mode: 'provisioned',
    status: 'on_sale',
    audience: 'all',
    delivery_ready: true,
    public_model: '',
    pool_id: '',
    gpu_count: 1,
    capacity_gb: 100,
    bandwidth_mbps: 1000,
    stock: 50,
    enforce_models: false,
    lockShape: false,
  }
}
const form = ref(emptyForm())
const modelOptions = computed(() => {
  const models = targets.value.models || []
  const opts = models.map((m) => ({ value: m, label: m }))
  const cur = form.value.public_model
  if (cur && !models.includes(cur)) opts.unshift({ value: cur, label: cur, hint: '路由未启用' })
  return opts
})
const poolOptions = computed(() => {
  const pools = targets.value.pools || []
  const opts = pools.map((p) => ({
    value: String(p.id),
    label: p.name || `资源池 #${p.id}`,
    hint: `${p.gpu_type || '未标卡型'} · 可用 ${p.available ?? 0}/${p.capacity ?? 0}`,
  }))
  const cur = String(form.value.pool_id || '')
  if (cur && !opts.some((o) => o.value === cur)) {
    opts.unshift({ value: cur, label: `资源池 #${cur}`, hint: '未启用或不存在' })
  }
  return opts
})
const linkHint = computed(() => {
  if (form.value.resource_type === 'token') return '在售时必须关联已启用的模型。推理按这个模型计费。'
  if (form.value.resource_type === 'compute') return '在售时必须关联启用中的算力资源池和模型。下单时再按资源池剩余卡数校验。'
  if (form.value.resource_type === 'storage') return '平台没有独立存储池，开通时按这里的容量创建。在售时容量和库存都要填写。Fake 交付默认不可下单。'
  return '平台没有独立带宽池，开通时按这里的带宽创建。在售时带宽和库存都要填写。Fake 交付默认不可下单。'
})
const unitChoices = computed(() => {
  const preferred = defaultBillUnit(form.value.resource_type, form.value.billing_mode)
  return BILL_UNITS.filter((u) => u.value === preferred)
})

function inShelf(item) {
  if (portal.value) return item.status === 'on_sale' && !!item.delivery_ready
  return item.status === shelfFilter.value
}
const filtered = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  return items.value.filter((x) => {
    if (!inShelf(x)) return false
    if (typeFilter.value && x.resource_type !== typeFilter.value) return false
    if (!q) return true
    return String(x.name || '').toLowerCase().includes(q) || String(x.sku_code || '').toLowerCase().includes(q)
  })
})
const onSale = computed(() => items.value.filter((x) => x.status === 'on_sale' && (!portal.value || x.delivery_ready)))
const offSale = computed(() => items.value.filter((x) => x.status !== 'on_sale'))
const types = computed(() => [...new Set(onSale.value.map((x) => x.resource_type))])
const emptyText = computed(() => {
  if (keyword.value.trim() || typeFilter.value) return '没有符合筛选的商品。'
  if (portal.value) return '还没有可购买的商品。'
  if (shelfFilter.value === 'off_sale') return '没有已下架的商品。'
  return '还没有在售商品。用「新建 SKU」添加，或启动控制面写入预置 Token / GPU。'
})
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
  if (item.resource_type === 'token') return `${toMillionPrice(p.input_price)} / ${toMillionPrice(p.output_price)}`
  if (Number(p.unit_price || 0) > 0) return formatMoney(p.unit_price)
  return '按量计费'
}
function priceUnit(item) {
  if (!item.price?.has_published) return ''
  const label = item.bill_unit_label || billUnitLabel(item.bill_unit)
  return label ? `/ ${label}` : ''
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
  if (orderBlock(item)) return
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
    notice.value = `已创建 ${row.order_no}。请在订单页完成支付。`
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
      bill_unit: item.bill_unit,
      spec: item.spec,
      status: item.status === 'on_sale' ? 'off_sale' : 'on_sale',
      delivery_ready: !!item.delivery_ready,
    })
    notice.value = item.status === 'on_sale'
      ? '已下架。目录默认只显示在售商品，切到「已下架」可以重新上架。'
      : '已重新上架。切回「在售」即可看到。'
    await reload()
  } catch (e) {
    error.value = e.message
  }
}

function specOf(item) {
  const s = item?.spec
  if (!s || typeof s !== 'object' || Array.isArray(s)) return {}
  return s
}

function listedModel(name) {
  if (!name || !targetsLoaded.value) return true
  return (targets.value.models || []).includes(name)
}

function listedPool(id) {
  if (!id || !targetsLoaded.value) return true
  return (targets.value.pools || []).some((p) => String(p.id) === String(id))
}

function bindingLabel(item) {
  const s = specOf(item)
  if (item.resource_type === 'token') {
    const model = s.public_model || s.model || (Array.isArray(s.models) ? s.models[0] : '')
    if (!model) return '未关联模型'
    return listedModel(model) ? `模型 ${model}` : `模型 ${model}（路由未启用）`
  }
  if (item.resource_type === 'compute') {
    if (!s.pool_id) return '未关联算力资源池'
    const model = s.model || s.public_model || ''
    const poolText = listedPool(s.pool_id) ? `资源池 #${s.pool_id}` : `资源池 #${s.pool_id}（未启用）`
    const cards = `${s.gpu_type || '资源池'} × ${s.gpu_count || 1}`
    const modelText = !model ? '' : listedModel(model) ? ` · 模型 ${model}` : ` · 模型 ${model}（路由未启用）`
    return `${poolText} · ${cards}${modelText}`
  }
  if (item.resource_type === 'storage') {
    if (!s.capacity_gb) return '未填写存储容量'
    return `容量 ${s.capacity_gb} GB · 库存 ${s.stock ?? '—'}`
  }
  if (!s.bandwidth_mbps) return '未填写带宽'
  return `带宽 ${s.bandwidth_mbps} Mbps · 库存 ${s.stock ?? '—'}`
}

function orderBlock(item) {
  if (!item || item.status !== 'on_sale') return ''
  if (!item.delivery_ready) return '交付未就绪，暂不能下单'
  const blocked = []
  for (const hint of item.bind_hints || []) {
    if (hint.relation !== 'must_bind') continue
    const name = hint.target_name || hint.target_sku_code
    const target = items.value.find((x) => x.sku_code === hint.target_sku_code)
    if (!target) blocked.push(`「${name}」当前不可售`)
    else if (target.status !== 'on_sale') blocked.push(`「${name}」已下架`)
    else if (!target.delivery_ready) blocked.push(`「${name}」还不能交付`)
  }
  if (!blocked.length) return ''
  return `必须同时开通的${blocked.join('、')}，暂不能下单`
}

function bindingOk(item) {
  if (item.status !== 'on_sale') return true
  const s = specOf(item)
  if (item.resource_type === 'token') {
    const model = s.public_model || s.model || (Array.isArray(s.models) ? s.models[0] : '')
    return !!model && listedModel(model)
  }
  if (item.resource_type === 'compute') {
    const model = s.model || s.public_model
    return !!s.pool_id && listedPool(s.pool_id) && !!model && listedModel(model) && Number(s.gpu_count) > 0
  }
  if (item.resource_type === 'storage') return Number(s.capacity_gb) > 0 && s.stock != null
  if (item.resource_type === 'network') return Number(s.bandwidth_mbps) > 0 && s.stock != null
  return true
}

function startCreate() {
  error.value = ''
  notice.value = ''
  form.value = emptyForm()
  editing.value = true
  loadTargets()
}

function startEdit(item) {
  const s = specOf(item)
  error.value = ''
  notice.value = ''
  form.value = {
    ...emptyForm(),
    id: item.id,
    sku_code: item.sku_code,
    name: item.name,
    resource_type: item.resource_type,
    billing_mode: item.billing_mode,
    bill_unit: item.bill_unit || defaultBillUnit(item.resource_type, item.billing_mode),
    delivery_mode: item.resource_type === 'token' ? 'entitlement' : 'provisioned',
    status: item.status,
    audience: item.audience || 'all',
    delivery_ready: item.delivery_ready !== false,
    public_model: s.public_model || s.model || (Array.isArray(s.models) ? s.models[0] : '') || '',
    pool_id: s.pool_id ? String(s.pool_id) : '',
    gpu_count: s.gpu_count || 1,
    capacity_gb: s.capacity_gb || 100,
    bandwidth_mbps: s.bandwidth_mbps || 1000,
    stock: s.stock == null ? 50 : Number(s.stock),
    enforce_models: !!s.enforce_models,
    lockShape: !!(item.refs && (item.refs.orders || item.refs.instances)),
  }
  editing.value = true
  loadTargets()
}

function onTypeChange() {
  if (form.value.resource_type === 'token') {
    form.value.billing_mode = 'metered'
    form.value.delivery_mode = 'entitlement'
    form.value.delivery_ready = true
  } else if (form.value.resource_type === 'compute') {
    form.value.billing_mode = 'metered'
    form.value.delivery_mode = 'provisioned'
    form.value.delivery_ready = true
  } else {
    form.value.billing_mode = 'subscription'
    form.value.delivery_mode = 'provisioned'
    if (!form.value.id) form.value.delivery_ready = false
  }
  onBillChange()
}

function onBillChange() {
  const choices = unitChoices.value.map((u) => u.value)
  if (!choices.includes(form.value.bill_unit)) {
    form.value.bill_unit = defaultBillUnit(form.value.resource_type, form.value.billing_mode)
  }
}

function buildSpec() {
  const f = form.value
  const onSale = f.status === 'on_sale'
  if (f.resource_type === 'token') {
    if (onSale && !f.public_model) throw new Error('请选择已启用路由上的模型')
    if (!f.public_model) return {}
    const spec = { public_model: f.public_model, model: f.public_model, models: [f.public_model] }
    if (f.enforce_models) spec.enforce_models = true
    return spec
  }
  if (f.resource_type === 'compute') {
    if (onSale && !f.pool_id) throw new Error('请选择启用中的算力资源池')
    if (onSale && !f.public_model) throw new Error('请选择开通实例时使用的模型')
    if (onSale && (!Number.isInteger(Number(f.gpu_count)) || Number(f.gpu_count) < 1)) {
      throw new Error('GPU 数量必须是大于 0 的整数')
    }
    const pool = (targets.value.pools || []).find((p) => String(p.id) === String(f.pool_id))
    const spec = {}
    if (f.pool_id) spec.pool_id = Number(f.pool_id)
    if (Number(f.gpu_count) > 0) spec.gpu_count = Number(f.gpu_count)
    if (pool?.gpu_type) spec.gpu_type = pool.gpu_type
    if (f.public_model) {
      spec.model = f.public_model
      spec.public_model = f.public_model
    }
    return spec
  }
  if (f.resource_type === 'storage') {
    if (onSale && !(Number(f.capacity_gb) > 0)) throw new Error('请填写大于 0 的存储容量')
    if (onSale && (f.stock == null || Number(f.stock) < 0)) throw new Error('请填写大于等于 0 的可售库存')
    return { capacity_gb: Number(f.capacity_gb) || 0, stock: Number(f.stock) || 0 }
  }
  if (onSale && !(Number(f.bandwidth_mbps) > 0)) throw new Error('请填写大于 0 的带宽')
  if (onSale && (f.stock == null || Number(f.stock) < 0)) throw new Error('请填写大于等于 0 的可售库存')
  return { bandwidth_mbps: Number(f.bandwidth_mbps) || 0, stock: Number(f.stock) || 0 }
}

async function loadTargets() {
  try {
    const data = await api.catalogTargets()
    targets.value = { models: data.models || [], pools: data.pools || [] }
    targetsLoaded.value = true
  } catch (e) {
    targets.value = { models: [], pools: [] }
    targetsLoaded.value = false
    if (!error.value) error.value = e.message
  }
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const body = {
      sku_code: form.value.sku_code,
      name: form.value.name,
      resource_type: form.value.resource_type,
      delivery_mode: form.value.resource_type === 'token' ? 'entitlement' : 'provisioned',
      billing_mode: form.value.billing_mode,
      bill_unit: form.value.bill_unit,
      status: form.value.status,
      audience: form.value.audience || 'all',
      delivery_ready: !!form.value.delivery_ready,
      spec: buildSpec(),
    }
    if (form.value.id) {
      await api.updateSKU(form.value.id, body)
      notice.value = '已保存关联。在售商品会按模型、资源池或容量规格开通。'
    } else {
      await api.createSKU(body)
      notice.value = '已创建 SKU。到价格页用同一个编码发布单价后，目录才会显示价格。'
    }
    editing.value = false
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function remove(item) {
  if (!confirm(`删除 SKU「${item.name}」？历史订单仍保留商品编码。未释放的资源需要先到「我的资源」释放。`)) return
  error.value = ''
  notice.value = ''
  try {
    await api.deleteSKU(item.id)
    notice.value = '已删除'
    await reload()
  } catch (e) {
    error.value = e.message
  }
}

onMounted(async () => {
  if (hasCap('tenant.read')) {
    try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
  }
  await Promise.all([reload(), loadTargets()])
})
</script>
