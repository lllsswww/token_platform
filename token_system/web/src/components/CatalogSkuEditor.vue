<template>
  <DraftFormModal
    :track="record"
    :open="open"
    :title="form.id ? '修改单品' : '上架一件单品'"
    subtitle="单价在商品卡片的「定价」里按商品编码发布。"
    label="单品"
    wide
    :dirty="recordDirty"
    :resumed="formResumed"
  >
  <form class="inset-form" @submit.prevent="save">
    <h2 class="section-label" style="margin-top:0;">{{ form.id ? '修改单品' : '上架一件单品' }}</h2>
    <div class="grid2">
      <div>
        <label>名称</label>
        <input v-model="form.name" required placeholder="例如 GPU H100 实例" />
      </div>
      <div>
        <label>商品编码</label>
        <input v-model="form.sku_code" required placeholder="sku-gpu-h100" autocomplete="off" :disabled="!!form.id" />
        <p class="muted tiny" style="margin-top:6px;">保存后不能改。单价按这个编码匹配已发布价格。</p>
      </div>
      <div>
        <label>类型</label>
        <select v-model="form.resource_type" :disabled="form.lockShape" @change="onTypeChange">
          <option value="compute">GPU</option>
          <option value="storage">存储</option>
          <option value="network">网络</option>
        </select>
      </div>
      <div>
        <label>怎么计费</label>
        <select v-model="form.billing_mode" :disabled="form.lockShape" @change="onBillChange">
          <option v-if="form.resource_type === 'compute'" value="metered">按量，用了再扣</option>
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
        <label>交付方式</label>
        <input value="开通实例" disabled />
      </div>
      <div>
        <label>是否在售</label>
        <select v-model="form.status">
          <option value="on_sale">在售</option>
          <option value="off_sale">下架</option>
        </select>
        <p v-if="priceHint" class="tiny price-gate-hint" :class="priceBlocked ? 'danger-text' : 'muted'" data-price-hint>
          {{ priceHint }}
          <button v-if="form.id" class="btn link" type="button" @click="emit('pricing')">去定价</button>
        </p>
      </div>
      <div>
        <label>谁可以买</label>
        <select v-model="form.audience">
          <option value="all">企业和个人都能买</option>
          <option value="enterprise">只卖给企业</option>
          <option value="personal">只卖给个人</option>
        </select>
      </div>
      <div v-if="form.resource_type === 'compute'" style="grid-column: 1 / -1;">
        <label>开通时用的模型</label>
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
          卡型和上限跟资源池走，避免填一套对不上的规格。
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
      <div v-if="(form.resource_type === 'storage' || form.resource_type === 'network') && !reportMode">
        <label>可售数量</label>
        <input v-model.number="form.stock" type="number" min="0" step="1" required />
      </div>
      <div v-if="(form.resource_type === 'storage' || form.resource_type === 'network') && reportMode" data-live-stock>
        <label>实时可售份数</label>
        <p class="mono" data-live-total>{{ live.anyLive ? `${live.total} 份` : '库存未上报或已过期' }}</p>
        <ul class="muted tiny" style="margin:6px 0 0; padding-left:18px;">
          <li v-for="r in live.rows" :key="r.key" data-live-row>
            {{ r.cluster_ref }} · {{ r.name || '默认' }} · {{ r.accounting }}{{ r.overcommit ? ` ×${r.overcommit}` : '' }}：
            <template v-if="r.units == null">{{ r.stateText || '未上报' }}（不是售罄）</template>
            <template v-else>{{ r.units }} 份</template>
          </li>
          <li v-if="!live.rows.length" data-live-empty>还没有任何集群上报这类资源，上架前需要先接入采集上报。</li>
        </ul>
        <p class="muted tiny" style="margin-top:6px;">可售份数按上报实时计算，不再手工填写。</p>
      </div>
      <div v-if="form.resource_type === 'storage' || form.resource_type === 'network'">
        <label class="inline-filter">
          <input v-model="form.delivery_ready" type="checkbox" />
          可以真实交付，允许下单
        </label>
        <p class="muted tiny" style="margin-top:6px;">存储和网络如果还是模拟交付，默认不能下单。确认能开通后再勾选。</p>
      </div>
    </div>
    <p class="muted tiny" style="margin-top:10px;">{{ linkHint }} 单价不在这里填，在商品卡片的「定价」里按商品编码发布。</p>
    <div class="actions" style="margin-top:14px;">
      <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
      <button class="btn" type="submit" :disabled="saving">保存</button>
    </div>
  </form>
  </DraftFormModal>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import DraftFormModal from './DraftFormModal.vue'
import SearchSelect from './SearchSelect.vue'
import { useDraftPage } from '../composables/formDraft'
import { BILL_UNITS, defaultBillUnit } from '../bill-unit'
import { sellableRows, specOf } from '../catalog-util'
import { priceStatusLabel, priceStatusOf } from '../sku-pricing'

// Create or edit one SKU. `item` is null to create. The page keeps the
// banners: it clears them on `start`, shows `fail`, and reloads on `saved`.
// `priceStatus` is the live price status of the SKU being edited (the page
// updates it after the pricing panel publishes); `pricing` asks the page to
// open the pricing panel.
const props = defineProps({
  item: { type: Object, default: null },
  targets: { type: Object, default: () => ({ models: [], pools: [] }) },
  priceStatus: { type: String, default: '' },
  draft: { type: Object, default: null },
})
const emit = defineEmits(['start', 'fail', 'saved', 'cancel', 'pricing'])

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

function formFromItem(item) {
  const s = specOf(item)
  return {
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
}

const form = ref(props.item ? formFromItem(props.item) : emptyForm())
const open = ref(true)
const saving = ref(false)

const pageDraft = useDraftPage('catalog')
const formResumed = pageDraft.resumed
const record = pageDraft.track({
  kind: 'sku',
  open,
  slot: () => (form.value.id ? `sku:${form.value.id}` : 'sku:new'),
  payload: () => ({ ...form.value }),
  title: () => (form.value.id ? '修改单品' : '上架一件单品'),
  hint: () => form.value.name || form.value.sku_code,
  apply(payload) {
    const lockShape = form.value.lockShape
    form.value = { ...emptyForm(), ...payload }
    if (payload.lockShape === undefined) form.value.lockShape = lockShape
  },
  afterClose() {
    emit('cancel')
  },
})
const recordDirty = record.dirty

onMounted(() => {
  if (props.draft?.payload) record.apply(props.draft.payload)
  else record.present(false)
})

// A subscription SKU can only go on sale with a price in force. The server
// checks this at the moment it goes on sale (create as on_sale, or off_sale ->
// on_sale); the form says so before saving. An existing SKU is judged by its
// live price status; for a new one the price is not known yet, so the hint is
// shown but the save is left to the server (the code may already have prices).
const wasOnSale = computed(() => !!props.item && props.item.status === 'on_sale')
const livePriceStatus = computed(() => props.priceStatus || (props.item ? priceStatusOf(props.item) : 'unpublished'))
const needsPrice = computed(() => (
  form.value.billing_mode === 'subscription' && form.value.status === 'on_sale' && !wasOnSale.value
))
const priceBlocked = computed(() => needsPrice.value && !!props.item && livePriceStatus.value !== 'published')
const priceHint = computed(() => {
  if (!needsPrice.value) return ''
  if (!props.item) return '包月商品需要先发布价格才能上架。建议先保存为下架，在「定价」里发布价格后再上架。'
  if (livePriceStatus.value === 'published') return ''
  return `价格状态：${priceStatusLabel(livePriceStatus.value)}。包月商品需要先发布价格才能上架。`
})

const modelOptions = computed(() => {
  const models = props.targets.models || []
  const opts = models.map((m) => ({ value: m, label: m }))
  const cur = form.value.public_model
  if (cur && !models.includes(cur)) opts.unshift({ value: cur, label: cur, hint: '路由未启用' })
  return opts
})
const poolOptions = computed(() => {
  const pools = props.targets.pools || []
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
// Report mode (INVENTORY_SOURCE=report): storage / network stock is computed
// from collector reports, so the form shows it instead of asking for a number.
const reportMode = computed(() => props.targets.inventory_source === 'report')
const live = computed(() => {
  const f = form.value
  const isStorage = f.resource_type === 'storage'
  return sellableRows(isStorage ? props.targets.storage : props.targets.network, isStorage ? f.capacity_gb : f.bandwidth_mbps)
})
const linkHint = computed(() => {
  if (reportMode.value && form.value.resource_type === 'storage') return '开通时按这里的容量创建，可售份数按集群上报实时计算。在售时至少要有一个匹配的存储目标。模拟交付默认不能下单。'
  if (reportMode.value && form.value.resource_type === 'network') return '开通时按这里的带宽创建，可售份数按集群上报实时计算。在售时至少要有一个匹配的网络目标。模拟交付默认不能下单。'
  if (form.value.resource_type === 'compute') return '在售时要关联启用中的资源池和模型。下单时再按资源池剩余卡数核对。'
  if (form.value.resource_type === 'storage') return '平台没有独立存储池，开通时按这里的容量创建。在售时容量和可售数量都要填。模拟交付默认不能下单。'
  return '平台没有独立带宽池，开通时按这里的带宽创建。在售时带宽和可售数量都要填。模拟交付默认不能下单。'
})
const unitChoices = computed(() => {
  const preferred = defaultBillUnit(form.value.resource_type, form.value.billing_mode)
  const allow = new Set([preferred, 'image', 'video_second', 'chars_10k'])
  return BILL_UNITS.filter((u) => allow.has(u.value))
})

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
    if (!form.value.id) {
      form.value.delivery_ready = false
      // a new subscription SKU has no price yet: start it off the shelf
      form.value.status = 'off_sale'
    }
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
  const selling = f.status === 'on_sale'
  if (f.resource_type === 'token') {
    if (selling && !f.public_model) throw new Error('请选择已启用路由上的模型')
    if (!f.public_model) return {}
    const spec = { public_model: f.public_model, model: f.public_model, models: [f.public_model] }
    if (f.enforce_models) spec.enforce_models = true
    return spec
  }
  if (f.resource_type === 'compute') {
    if (selling && !f.pool_id) throw new Error('请选择启用中的算力资源池')
    if (selling && !f.public_model) throw new Error('请选择开通实例时使用的模型')
    if (selling && (!Number.isInteger(Number(f.gpu_count)) || Number(f.gpu_count) < 1)) {
      throw new Error('GPU 数量必须是大于 0 的整数')
    }
    const pool = (props.targets.pools || []).find((p) => String(p.id) === String(f.pool_id))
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
    if (selling && !(Number(f.capacity_gb) > 0)) throw new Error('请填写大于 0 的存储容量')
    if (reportMode.value) return { capacity_gb: Number(f.capacity_gb) || 0 }
    if (selling && (f.stock == null || Number(f.stock) < 0)) throw new Error('请填写大于等于 0 的可售数量')
    return { capacity_gb: Number(f.capacity_gb) || 0, stock: Number(f.stock) || 0 }
  }
  if (selling && !(Number(f.bandwidth_mbps) > 0)) throw new Error('请填写大于 0 的带宽')
  if (reportMode.value) return { bandwidth_mbps: Number(f.bandwidth_mbps) || 0 }
  if (selling && (f.stock == null || Number(f.stock) < 0)) throw new Error('请填写大于等于 0 的可售数量')
  return { bandwidth_mbps: Number(f.bandwidth_mbps) || 0, stock: Number(f.stock) || 0 }
}

async function save() {
  saving.value = true
  emit('start')
  try {
    if (priceBlocked.value) throw new Error(`${priceHint.value}请先在「定价」里发布价格，或把状态改成下架再保存。`)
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
      record.settle()
      emit('saved', '单品已保存。在售商品会按模型、资源池或容量规格开通。')
    } else {
      await api.createSKU(body)
      record.settle()
      emit('saved', body.status === 'on_sale'
        ? '单品已上架。这里显示的是已按同一编码发布的价格。'
        : '单品已保存，目前是下架状态。到卡片的「定价」发布价格后，再重新上架。')
    }
  } catch (e) {
    emit('fail', e.message)
  } finally {
    saving.value = false
  }
}
</script>
