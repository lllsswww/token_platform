<template>
  <DraftFormModal
    :track="record"
    :open="open"
    :title="`定价 · ${sku.name}`"
    subtitle="版本管理、发布与询价预览。"
    label="定价"
    wide
    :dirty="recordDirty"
    :resumed="formResumed"
  >
  <section class="inset-form sku-pricing" aria-label="商品定价">
    <div class="sku-pricing-head">
      <div>
        <h2 class="section-label" style="margin:0;">定价 · {{ sku.name }}</h2>
        <div class="muted tiny mono">{{ sku.sku_code }} · 计费单位 {{ unitLabel }}</div>
      </div>
      <div class="sku-pricing-head-end">
        <span class="badge" :class="statusTone">{{ statusLabel }}</span>
        <button class="btn link" type="button" @click="record.askClose()">收起</button>
      </div>
    </div>

    <div v-if="error" class="alert err" role="alert">{{ error }}</div>
    <p v-if="loading" class="muted">正在读取价格版本…</p>

    <template v-else>
      <div class="price-now">
        <div v-if="current" class="price-now-main">
          <span class="muted tiny">当前生效价（v{{ current.version }}）</span>
          <div class="sku-price">
            <span class="cur">{{ current.currency }}</span>
            {{ trim(current.unit_price) }}
            <span class="unit">/ {{ unitLabel }}</span>
          </div>
          <p class="muted tiny">{{ formatTime(current.effective_from) }} 起生效<template v-if="current.effective_to">，{{ formatTime(current.effective_to) }} 止（之后回到更早的已发布版本，没有就是无价格）</template></p>
        </div>
        <div v-else class="price-now-main">
          <span class="muted tiny">当前生效价</span>
          <p class="danger-text" style="margin:4px 0;">没有生效中的价格。{{ noPriceHint }}</p>
        </div>
        <p v-if="upcoming" class="tiny price-upcoming">
          即将生效：v{{ upcoming.version }}，{{ upcoming.currency }} {{ trim(upcoming.unit_price) }} / {{ unitLabel }}，{{ formatTime(upcoming.effective_from) }} 起。
        </p>
      </div>

      <h3 class="section-label">价格版本</h3>
      <p v-if="!rows.length" class="muted tiny">还没有任何版本。在下面新建一个草稿。</p>
      <div v-else class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>版本</th>
              <th>状态</th>
              <th class="num">单价</th>
              <th>币种</th>
              <th>生效时间</th>
              <th>失效时间</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in rows" :key="p.id" :data-plan="p.id">
              <td>v{{ p.version }}</td>
              <td><span class="badge" :class="phaseTone(p.phase)">{{ phaseLabel(p.phase) }}</span></td>
              <td class="num">{{ trim(p.unit_price) || '—' }}</td>
              <td>{{ p.currency }}</td>
              <td class="tiny">{{ p.effective_from ? formatTime(p.effective_from) : '—' }}</td>
              <td class="tiny">{{ p.effective_to ? formatTime(p.effective_to) : '—' }}</td>
              <td>
                <Can cap="price.publish">
                  <template v-if="p.phase === 'draft'">
                    <button class="btn link" type="button" :disabled="busy" @click="startEdit(p)">编辑</button>
                    <button class="btn link" type="button" :disabled="busy" @click="publish(p)">发布</button>
                    <button class="btn link" type="button" :disabled="busy" @click="removeDraft(p)">删除</button>
                  </template>
                  <button v-else-if="p.phase === 'retired'" class="btn link" type="button" :disabled="busy" @click="restore(p)">恢复</button>
                  <button v-else class="btn link" type="button" :disabled="busy" @click="retire(p)">下线</button>
                </Can>
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <Can cap="price.publish">
        <form class="price-form" @submit.prevent="saveDraft">
          <h3 class="section-label">{{ form.id ? `编辑草稿 v${editingVersion}` : '新建价格草稿' }}</h3>
          <div class="grid2">
            <div>
              <label for="sp-unit">单价（每 {{ unitLabel }}）</label>
              <input id="sp-unit" v-model="form.unit_price" inputmode="decimal" placeholder="例如 10" autocomplete="off" />
            </div>
            <div>
              <label for="sp-ccy">币种</label>
              <select id="sp-ccy" v-model="form.currency">
                <option v-for="c in currencies" :key="c" :value="c">{{ c }}</option>
              </select>
            </div>
            <div style="grid-column: 1 / -1;">
              <label for="sp-from">生效时间（发布时用，留空 = 立即生效）</label>
              <input id="sp-from" v-model="form.effective_from" type="datetime-local" />
              <p class="muted tiny" style="margin-top:6px;">晚于现在的时间会让这一版先显示为「即将生效」，到点才开始收费。</p>
            </div>
            <div style="grid-column: 1 / -1;">
              <label for="sp-to">失效时间（可选，留空 = 一直有效，直到下线）</label>
              <input id="sp-to" v-model="form.effective_to" type="datetime-local" />
              <p class="muted tiny" style="margin-top:6px;">到点后这一版自动停止收费，价格回到更早的已发布版本；没有更早的版本就变成「已过期」，包月商品无法下单。适合限时活动价。</p>
            </div>
          </div>
          <p v-if="note" class="alert" :class="note.warn ? 'err' : 'ok'" role="note" style="margin-top:10px;">{{ note.text }}</p>
          <p v-if="formError" class="alert err" role="alert" style="margin-top:10px;">{{ formError }}</p>
          <div class="actions" style="margin-top:12px;">
            <button v-if="form.id" class="btn secondary" type="button" :disabled="busy" @click="resetForm">取消编辑</button>
            <button class="btn secondary" type="submit" :disabled="busy">{{ form.id ? '保存草稿' : '保存为草稿' }}</button>
            <button class="btn" type="button" :disabled="busy" @click="saveAndPublish">保存并发布</button>
          </div>
        </form>
      </Can>

      <div class="price-quote">
        <h3 class="section-label">询价预览</h3>
        <label for="sp-qty">数量（{{ unitLabel }}）</label>
        <input id="sp-qty" v-model="qty" inputmode="decimal" style="max-width:10rem;" />
        <p v-if="currentAmount" class="tiny" data-quote="current">
          按当前生效价：{{ qty }} × {{ trim(current.unit_price) }} = <strong>{{ current.currency }} {{ currentAmount }}</strong>
        </p>
        <p v-if="draftAmount" class="tiny" data-quote="draft">
          按表单里的草稿价：{{ qty }} × {{ form.unit_price }} = <strong>{{ String(form.currency).toUpperCase() }} {{ draftAmount }}</strong>
        </p>
        <p v-if="!currentAmount && !draftAmount" class="muted tiny">填数量，并有生效价或草稿单价时显示金额。</p>
        <p class="muted tiny">这里只做单价 × 数量；包月商品下单时一次收一个周期，按量的 GPU 按用量结算。</p>
      </div>
    </template>
  </section>
  </DraftFormModal>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { api } from '../api'
import { useConfirm } from '../composables/useConfirm'
import { useDraftPage } from '../composables/formDraft'
import { useToast } from '../composables/useToast'
import { describeError } from '../error-codes'
import Can from './Can.vue'
import DraftFormModal from './DraftFormModal.vue'
import {
  PHASE_LABEL, PHASE_TONE, annotatePlans, buildPriceBody, currencyNote, currentPlan, publishBody,
  emptyPriceForm, fallbackAfterRetire, formFromPlan, platformPlans, previewAmount, priceStatusLabel,
  priceStatusTone, trimZeros, unitLabelOf, validatePriceForm,
} from '../sku-pricing'

// Pricing of one SKU: versions (draft / published / retired), the price in
// force, create-draft / publish / retire / restore, and a quote preview.
// `sku` is one row of the catalog list. `priceStatus` is its current status;
// the page passes the live value so the badge follows a reload. `changed` is
// emitted after anything that can change the status, so the page reloads.
const props = defineProps({
  sku: { type: Object, required: true },
  priceStatus: { type: String, default: '' },
  draft: { type: Object, default: null },
})
const emit = defineEmits(['changed', 'close'])

const { ask } = useConfirm()
const toast = useToast()

const open = ref(true)
const pageDraft = useDraftPage('catalog')
const formResumed = pageDraft.resumed
const record = pageDraft.track({
  kind: 'price',
  open,
  slot: () => `price:${props.sku.id}`,
  payload: () => ({
    sku_id: props.sku.id,
    ...form.value,
  }),
  title: () => `定价 · ${props.sku.name}`,
  hint: () => props.sku.sku_code,
  apply(payload) {
    const { sku_id: _sku, ...rest } = payload || {}
    form.value = { ...emptyPriceForm(), ...rest }
    formError.value = ''
  },
  afterClose() {
    emit('close')
  },
})
const recordDirty = record.dirty

const plans = ref([])
const rates = ref([])
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const formError = ref('')
const form = ref(emptyPriceForm())
const qty = ref('1')

const unitLabel = computed(() => unitLabelOf(props.sku) || '单位')
const statusLabel = computed(() => priceStatusLabel(props.priceStatus || props.sku.price_status))
const statusTone = computed(() => priceStatusTone(props.priceStatus || props.sku.price_status))
const rows = computed(() => annotatePlans(plans.value))
const current = computed(() => currentPlan(plans.value))
const upcoming = computed(() => (
  rows.value
    .filter((p) => p.phase === 'scheduled')
    .sort((a, b) => Date.parse(a.effective_from) - Date.parse(b.effective_from))[0] || null
))
const publicModel = computed(() => plans.value[0]?.public_model || props.sku.sku_code)
const editingVersion = computed(() => plans.value.find((p) => p.id === form.value.id)?.version || '')
const note = computed(() => currencyNote(form.value.currency, rates.value))
const noPriceHint = computed(() => (
  props.sku.billing_mode === 'subscription' ? '包月商品没有价格时不能上架，也不能下单。' : '没有价格时按量商品无法计费。'
))
const currencies = computed(() => {
  const set = new Set(['CNY'])
  for (const r of rates.value) {
    if (r.from_ccy) set.add(String(r.from_ccy).toUpperCase())
  }
  for (const p of plans.value) set.add(p.currency)
  if (form.value.currency) set.add(String(form.value.currency).toUpperCase())
  return [...set]
})
const currentAmount = computed(() => (current.value ? previewAmount(current.value.unit_price, qty.value) : ''))
const draftAmount = computed(() => (
  validatePriceForm(form.value) ? '' : previewAmount(form.value.unit_price, qty.value)
))

function trim(v) {
  return trimZeros(v)
}
function phaseLabel(p) {
  return PHASE_LABEL[p] || p
}
function phaseTone(p) {
  return PHASE_TONE[p] || ''
}
function formatTime(iso) {
  const t = Date.parse(iso)
  if (Number.isNaN(t)) return ''
  return new Date(t).toLocaleString('zh-CN', { hour12: false })
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await api.listPrices(`sku_code=${encodeURIComponent(props.sku.sku_code)}`)
    plans.value = platformPlans(res)
  } catch (e) {
    error.value = describeError(e, '读取价格失败').message || e.message
  } finally {
    loading.value = false
  }
  // the exchange-rate table only feeds a hint: a failure must not hide the prices
  try {
    const fx = await api.listFX()
    rates.value = Array.isArray(fx) ? fx : fx?.items || []
  } catch {
    rates.value = []
  }
}

function resetForm() {
  form.value = emptyPriceForm()
  formError.value = ''
}

function startEdit(plan) {
  pageDraft.requestLeave(() => {
    form.value = formFromPlan(plan)
    formError.value = ''
    record.present(false)
  })
}

// Runs one write: Toast on failure (a cancelled re-verification shows nothing),
// reloads the versions, and tells the page.
async function run(work, done) {
  busy.value = true
  try {
    await work()
    if (done) toast.success(done)
    await load()
    emit('changed')
    return true
  } catch (e) {
    toast.error(e)
    return false
  } finally {
    busy.value = false
  }
}

async function persistDraft() {
  const problem = validatePriceForm(form.value)
  if (problem) {
    formError.value = problem
    return null
  }
  formError.value = ''
  const body = buildPriceBody(props.sku, form.value, publicModel.value)
  if (form.value.id) return api.updatePrice(form.value.id, body)
  return api.createPrice(body)
}

async function saveDraft() {
  const ok = await saveOnly()
  if (ok) {
    resetForm()
    record.settle()
    record.present(false)
  }
}

async function saveOnly() {
  busy.value = true
  try {
    const saved = await persistDraft()
    if (!saved) return false
    toast.success(`已保存草稿 v${saved.version}。发布后才会生效。`)
    await load()
    return true
  } catch (e) {
    if (e?.code === 'INVALID_REQUEST' || e?.status === 400) formError.value = describeError(e).message || e.message
    else toast.error(e)
    return false
  } finally {
    busy.value = false
  }
}

async function saveAndPublish() {
  const problem = validatePriceForm(form.value)
  if (problem) {
    formError.value = problem
    return
  }
  const when = publishBody(form.value)
  const ok = await ask({
    level: 'caution',
    title: '保存并发布价格',
    message: `把「${props.sku.name}」的价格发布为 ${String(form.value.currency).toUpperCase()} ${form.value.unit_price} / ${unitLabel.value}？`,
    impact: publishImpact(when),
    confirmText: '发布',
  })
  if (!ok) return
  busy.value = true
  try {
    const saved = await persistDraft()
    if (!saved) return
    await api.publishPrice(saved.id, when)
    toast.success(`已发布 v${saved.version}`)
    resetForm()
    record.settle()
    record.present(false)
    await load()
    emit('changed')
  } catch (e) {
    // the draft may already be saved: show what is on the server now
    await load()
    toast.error(e)
  } finally {
    busy.value = false
  }
}

function publishImpact(when) {
  const lines = []
  if (when.effective_from) lines.push(`从 ${formatTime(when.effective_from)} 起生效，之前仍按现有价格。`)
  else lines.push('立即生效，之后新订单按这个价格。')
  if (when.effective_to) lines.push(`${formatTime(when.effective_to)} 到点自动失效，之后回到更早的已发布版本（没有就没有价格）。`)
  lines.push('发布后这一版不能再改，只能下线或发布新版本。')
  return lines
}

async function publish(plan) {
  const when = publishBody(form.value.id === plan.id ? form.value : {})
  const ok = await ask({
    level: 'caution',
    title: '发布价格',
    message: `发布「${props.sku.name}」v${plan.version}：${plan.currency} ${trim(plan.unit_price)} / ${unitLabel.value}？`,
    impact: publishImpact(when),
    confirmText: '发布',
  })
  if (!ok) return
  await run(() => api.publishPrice(plan.id, when), `已发布 v${plan.version}`)
}

async function retire(plan) {
  const fallback = fallbackAfterRetire(plans.value, plan)
  const impact = []
  if (plan.phase === 'current') {
    impact.push(fallback
      ? `下线后回到 v${fallback.version}：${fallback.currency} ${trim(fallback.unit_price)} / ${unitLabel.value}。`
      : '没有其他生效版本：下线后这件商品没有价格。包月商品会无法下单。')
  } else {
    impact.push('这一版目前没有在收费，下线不影响现有订单。')
  }
  impact.push('已有订单不受影响；之后可以「恢复」。')
  const ok = await ask({
    level: 'caution',
    title: '下线价格',
    message: `下线「${props.sku.name}」的 v${plan.version}？`,
    impact,
    confirmText: '下线',
  })
  if (!ok) return
  await run(() => api.retirePrice(plan.id), `已下线 v${plan.version}`)
}

function restoreImpact(plan) {
  const lines = ['恢复为已发布，生效时间保持原值。', '如果它比当前生效版本新，之后的新订单立刻按它收费。']
  if (plan.effective_to && Date.parse(plan.effective_to) <= Date.now()) {
    lines.push(`它的失效时间（${formatTime(plan.effective_to)}）已过，恢复后也不会生效；需要的话请发布新版本。`)
  }
  return lines
}

async function restore(plan) {
  const ok = await ask({
    level: 'caution',
    title: '恢复价格',
    message: `恢复「${props.sku.name}」的 v${plan.version}（${plan.currency} ${trim(plan.unit_price)} / ${unitLabel.value}）？`,
    impact: restoreImpact(plan),
    confirmText: '恢复',
  })
  if (!ok) return
  await run(() => api.restorePrice(plan.id), `已恢复 v${plan.version}`)
}

async function removeDraft(plan) {
  const ok = await ask({
    level: 'caution',
    title: '删除草稿',
    message: `删除「${props.sku.name}」的草稿 v${plan.version}？`,
    impact: ['只删除草稿，已发布的版本不受影响。', '删除后不能恢复。'],
    confirmText: '删除',
  })
  if (!ok) return
  if (form.value.id === plan.id) resetForm()
  await run(() => api.deletePrice(plan.id), '已删除草稿')
}

onMounted(async () => {
  await load()
  if (props.draft?.payload) record.apply(props.draft.payload)
  else record.present(false)
})
watch(() => props.sku.sku_code, () => {
  resetForm()
  load()
})
</script>
