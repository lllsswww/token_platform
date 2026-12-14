<template>
  <DraftFormModal
    :track="record"
    :open="open"
    :title="bundleForm.id ? '修改套餐' : '编排一套套餐'"
    subtitle="勾选要放进这套的商品；结算价以已发布的价格为准。"
    label="套餐"
    wide
    :dirty="recordDirty"
    :resumed="formResumed"
  >
  <form class="inset-form" @submit.prevent="save">
    <h2 class="section-label" style="margin-top:0;">{{ bundleForm.id ? '修改套餐' : '编排一套套餐' }}</h2>
    <div class="grid2">
      <div>
        <label>套餐名称</label>
        <input v-model="bundleForm.name" required placeholder="例如 GPU 工作站" />
      </div>
      <div>
        <label>场景</label>
        <select v-model="bundleForm.scenario_code">
          <option v-for="sc in scenarioChoices" :key="sc.code" :value="sc.code">{{ sc.name }}</option>
        </select>
        <p v-if="selectedScenario?.summary" class="muted tiny" style="margin-top:6px;">{{ selectedScenario.summary }}</p>
      </div>
      <div v-if="bundleForm.id">
        <label>编排来源</label>
        <input :value="bundleForm.bundle_type === 'custom' ? '定制套餐' : '平台套餐'" disabled />
      </div>
      <div>
        <label>是否在售</label>
        <select v-model="bundleForm.status">
          <option value="on_sale">在售</option>
          <option value="off_sale">下架</option>
        </select>
      </div>
      <div>
        <label>可用月数</label>
        <input v-model="bundleForm.duration_months" type="number" min="0" step="1" placeholder="不填表示不限时长" />
      </div>
    </div>
    <p class="muted tiny" style="margin-top:10px;">勾选要放进这套的商品，每件按 1 份。下单时还会按规则补上必须一起开通的网络和存储。结算价以已发布的价格为准。</p>
    <div v-if="hasCap('bundle.write')" style="margin-top:12px;">
      <button class="btn link" type="button" @click="scenarioCreating = !scenarioCreating">{{ scenarioCreating ? '收起新增场景' : '新增场景' }}</button>
      <div v-if="scenarioCreating" class="grid2" style="margin-top:8px;">
        <div>
          <label>场景编码</label>
          <input v-model="scenarioDraft.code" placeholder="例如 finetune" autocomplete="off" />
        </div>
        <div>
          <label>场景名称</label>
          <input v-model="scenarioDraft.name" placeholder="例如 微调" />
        </div>
        <div style="grid-column: 1 / -1;">
          <label>一行说明</label>
          <input v-model="scenarioDraft.summary" placeholder="显示在筛选和卡片上" />
        </div>
        <div style="grid-column: 1 / -1;">
          <p class="muted tiny">必须包含</p>
          <div class="check-grid">
            <label v-for="opt in scenarioTypeOptions" :key="opt.type" class="check">
              <input v-model="scenarioDraft.required_types" type="checkbox" :value="opt.type" />
              <span>{{ opt.label }}</span>
            </label>
          </div>
        </div>
        <div>
          <button class="btn secondary" type="button" :disabled="scenarioSaving" @click="saveScenario">保存场景</button>
        </div>
      </div>
    </div>
    <p v-if="!skuPickGroups.length" class="muted tiny" style="margin-top:10px;">还没有单品。先上架 GPU、存储或网络，再来编排套餐。</p>
    <div v-for="group in skuPickGroups" :key="group.type" style="margin-top:12px;">
      <p class="muted tiny">{{ group.label }}</p>
      <div class="check-grid">
        <label v-for="sku in group.items" :key="sku.id" class="check">
          <input v-model="bundleForm.sku_ids" type="checkbox" :value="sku.id" />
          <span>{{ sku.name }}</span>
          <span class="mono muted">{{ sku.sku_code }}</span>
          <span v-if="sku.status !== 'on_sale'" class="muted tiny">已下架</span>
        </label>
      </div>
    </div>
    <div class="actions" style="margin-top:14px;">
      <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
      <button class="btn" type="submit" :disabled="saving || !bundleForm.sku_ids.length || !!bundleGap">保存套餐</button>
      <span v-if="bundleGap" class="tiny danger-text">{{ bundleGap }}</span>
    </div>
  </form>
  </DraftFormModal>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import DraftFormModal from './DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import { SKU_TYPES, typeLabel } from '../catalog-util'

// Create or edit one bundle (and, for bundle.write holders, add a scenario).
// `item` is null to create. The page keeps the banners: it clears them on
// `start` (argument 'error' clears only the error), shows `fail`/`notice`,
// and reloads on `saved`. `reload` is awaited after a scenario was saved so
// the new scenario can be selected right away.
const props = defineProps({
  item: { type: Object, default: null },
  skus: { type: Array, default: () => [] },
  bundles: { type: Array, default: () => [] },
  scenarios: { type: Array, default: () => [] },
  reload: { type: Function, required: true },
  draft: { type: Object, default: null },
})
const emit = defineEmits(['start', 'fail', 'notice', 'saved', 'cancel'])

const scenarioTypeOptions = [
  { type: 'compute', label: 'GPU' },
  { type: 'storage', label: '存储' },
  { type: 'network', label: '网络' },
]

const activeScenarios = computed(() => props.scenarios.filter((sc) => sc.status !== 'disabled'))

function initialForm() {
  const item = props.item
  if (item) {
    return {
      id: item.id,
      name: item.name,
      status: item.status || 'on_sale',
      duration_months: item.duration_months || '',
      sku_ids: (item.items || []).map((it) => it.sku_id).filter(Boolean),
      scenario_code: item.scenario_code || 'general',
      bundle_type: item.bundle_type || 'standard',
    }
  }
  const preferred = activeScenarios.value.find((sc) => sc.code === 'inference') || activeScenarios.value[0]
  return {
    id: 0,
    name: '',
    status: 'on_sale',
    duration_months: '',
    sku_ids: [],
    scenario_code: preferred?.code || 'general',
    bundle_type: 'standard',
  }
}

const bundleForm = reactive(initialForm())
const open = ref(true)
const saving = ref(false)
const scenarioCreating = ref(false)
const scenarioSaving = ref(false)
const scenarioDraft = reactive({
  code: '',
  name: '',
  summary: '',
  required_types: [],
})

function bundlePayload() {
  return {
    ...bundleForm,
    sku_ids: [...bundleForm.sku_ids],
    scenarioDraft: {
      code: scenarioDraft.code,
      name: scenarioDraft.name,
      summary: scenarioDraft.summary,
      required_types: [...scenarioDraft.required_types],
    },
    scenarioCreating: scenarioCreating.value,
  }
}

const pageDraft = useDraftPage('catalog')
const formResumed = pageDraft.resumed
const record = pageDraft.track({
  kind: 'bundle',
  open,
  slot: () => (bundleForm.id ? `bundle:${bundleForm.id}` : 'bundle:new'),
  payload: bundlePayload,
  title: () => (bundleForm.id ? '修改套餐' : '编排一套套餐'),
  hint: () => bundleForm.name,
  apply(payload) {
    const sku_ids = Array.isArray(payload.sku_ids) ? payload.sku_ids.slice() : []
    Object.assign(bundleForm, {
      id: 0,
      name: '',
      status: 'on_sale',
      duration_months: '',
      sku_ids: [],
      scenario_code: 'general',
      bundle_type: 'standard',
    }, payload, { sku_ids })
    if (payload.scenarioDraft) {
      scenarioDraft.code = payload.scenarioDraft.code || ''
      scenarioDraft.name = payload.scenarioDraft.name || ''
      scenarioDraft.summary = payload.scenarioDraft.summary || ''
      scenarioDraft.required_types = Array.isArray(payload.scenarioDraft.required_types)
        ? payload.scenarioDraft.required_types.slice()
        : []
    }
    scenarioCreating.value = !!payload.scenarioCreating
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

const scenarioChoices = computed(() => {
  const list = activeScenarios.value.slice()
  const cur = bundleForm.scenario_code
  if (cur && !list.some((sc) => sc.code === cur)) {
    const named = props.bundles.find((item) => item.scenario_code === cur)
    list.push({ code: cur, name: named?.scenario_name || '当前场景', summary: named?.scenario_summary || '', required_types: [], status: 'disabled' })
  }
  return list
})
const selectedScenario = computed(() => scenarioChoices.value.find((sc) => sc.code === bundleForm.scenario_code) || null)
const bundleGap = computed(() => {
  const need = selectedScenario.value?.required_types || []
  if (!need.length) return ''
  const have = new Set()
  for (const id of bundleForm.sku_ids) {
    const sku = props.skus.find((item) => item.id === id)
    if (sku) have.add(sku.resource_type)
  }
  const names = { compute: 'GPU', storage: '存储', network: '网络' }
  const missing = need.filter((typ) => !have.has(typ)).map((typ) => names[typ] || typ)
  return missing.length ? `还缺${missing.join('、')}，保存前请勾选。` : ''
})
const skuPickGroups = computed(() => SKU_TYPES
  .map((type) => ({
    type,
    label: typeLabel(type),
    items: props.skus.filter((sku) => sku.resource_type === type),
  }))
  .filter((group) => group.items.length))

async function save() {
  if (!bundleForm.sku_ids.length) {
    emit('fail', '请至少勾选一件商品。')
    return
  }
  saving.value = true
  emit('start')
  try {
    const body = {
      name: bundleForm.name,
      status: bundleForm.status,
      scenario_code: bundleForm.scenario_code || 'general',
      duration_months: Number(bundleForm.duration_months) || 0,
      items: bundleForm.sku_ids.map((id) => ({ sku_id: id, quantity: '1' })),
    }
    if (bundleForm.id) {
      const current = props.bundles.find((item) => item.id === bundleForm.id)
      body.bundle_type = current?.bundle_type || 'standard'
      body.price_mode = current?.price_mode || 'sum'
      await api.updateBundle(bundleForm.id, body)
      record.settle()
      emit('saved', '套餐已更新。')
    } else {
      await api.createBundle(body)
      record.settle()
      emit('saved', '套餐已保存。在售之后，客户可以在这里直接选这套。')
    }
  } catch (e) {
    emit('fail', e.message)
  } finally {
    saving.value = false
  }
}

async function saveScenario() {
  const code = scenarioDraft.code.trim()
  if (!/^[a-z][a-z0-9-]{0,31}$/.test(code)) {
    emit('fail', '场景编码需以小写字母开头，只能含小写字母、数字或连字符，且不超过 32 位。')
    return
  }
  if (!scenarioDraft.name.trim()) {
    emit('fail', '请填写场景名称。')
    return
  }
  scenarioSaving.value = true
  emit('start', 'error')
  try {
    const row = await api.createBundleScenario({
      code,
      name: scenarioDraft.name.trim(),
      summary: scenarioDraft.summary.trim(),
      required_types: scenarioDraft.required_types.slice(),
      sort: props.scenarios.length + 1,
      status: 'active',
    })
    scenarioCreating.value = false
    scenarioDraft.code = ''
    scenarioDraft.name = ''
    scenarioDraft.summary = ''
    scenarioDraft.required_types = []
    await props.reload()
    bundleForm.scenario_code = row.code || code
    emit('notice', '场景已保存，可以选进套餐。')
  } catch (e) {
    emit('fail', e.message)
  } finally {
    scenarioSaving.value = false
  }
}
</script>
