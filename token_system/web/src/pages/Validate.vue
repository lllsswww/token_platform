<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>

    <div class="toolbar">
      <Can cap="validate.write">
        <button class="btn" type="button" @click="startCreate">新建规则</button>
      </Can>
    </div>

    <DraftFormModal
      :track="record"
      :open="editing"
      :title="form.id ? '编辑校验规则' : '新建校验规则'"
      subtitle="同一维度只能有一条规则；更细的维度覆盖更粗的。"
      label="校验规则"
      wide
      :dirty="recordDirty"
      :resumed="formResumed"
    >
    <form class="inset-form" @submit.prevent="save">
      <div class="hint-row">同一维度只能有一条规则。更细的维度覆盖更粗的：Key &gt; 租户 &gt; 全平台。</div>
      <div class="grid2">
        <div>
          <label>维度</label>
          <select v-model="form.scope" :disabled="!!form.id" @change="onScopeChange">
            <option v-if="canGlobal" value="global">全平台默认</option>
            <option value="tenant">租户</option>
            <option value="token">API Key</option>
          </select>
        </div>
        <div v-if="form.scope === 'tenant'">
          <label>租户</label>
          <TenantSelect v-model="form.scope_id" :tenants="tenants" required number placeholder="请选择租户" />
        </div>
        <div v-if="form.scope === 'token'">
          <label>API Key</label>
          <SearchSelect v-model="form.scope_id" :options="tokenSelectOptions" required number placeholder="请选择 API Key" search-placeholder="搜索 API Key" />
        </div>
        <div>
          <label>max_tokens 上限（空=不限制）</label>
          <input v-model="form.max_tokens_limit" type="number" min="1" placeholder="例如 4096" />
        </div>
        <div>
          <label>temperature 最小</label>
          <input v-model="form.temperature_min" type="number" step="0.01" placeholder="空=不限制" />
        </div>
        <div>
          <label>temperature 最大</label>
          <input v-model="form.temperature_max" type="number" step="0.01" placeholder="空=不限制" />
        </div>
        <div>
          <label>top_p 最小</label>
          <input v-model="form.top_p_min" type="number" step="0.01" placeholder="空=不限制" />
        </div>
        <div>
          <label>top_p 最大</label>
          <input v-model="form.top_p_max" type="number" step="0.01" placeholder="空=不限制" />
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="enabled">启用</option>
            <option value="disabled">停用</option>
          </select>
        </div>
        <div class="check-col">
          <label class="check"><input v-model="form.allow_sse" type="checkbox" /> 允许 SSE</label>
          <label class="check"><input v-model="form.allow_tools" type="checkbox" /> 允许 tools</label>
          <label class="check"><input v-model="form.allow_multimodal" type="checkbox" /> 允许多模态</label>
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>
    </DraftFormModal>

    <div v-for="group in groups" :key="group.scope" class="cap-group" style="margin-bottom: 14px;">
      <h2>{{ group.title }}</h2>
      <p class="muted" style="margin: 0 0 10px; font-size: 13px;">{{ group.blurb }}</p>
      <table>
        <thead>
          <tr>
            <th>对象</th>
            <th>范围 / 开关</th>
            <th>状态</th>
            <th v-if="canWrite">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="group.items.length === 0">
            <td :colspan="canWrite ? 4 : 3" class="muted">暂无规则，这一档不额外限制</td>
          </tr>
          <tr v-for="item in group.items" :key="item.id">
            <td>{{ item.scope_name || scopeLabel(item) }}</td>
            <td class="muted">{{ summary(item) }}</td>
            <td><span class="badge" :class="item.status === 'enabled' ? 'on' : 'off'">{{ item.status === 'enabled' ? '启用' : '停用' }}</span></td>
            <td v-if="canWrite">
              <template v-if="canEditRow(item)">
                <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
                <button class="btn link" type="button" @click="remove(item)">删除</button>
              </template>
              <span v-else class="muted">平台默认</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import TenantSelect from '../components/TenantSelect.vue'
import SearchSelect from '../components/SearchSelect.vue'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import { tokenOptions } from '../select-options'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask: askConfirm } = useConfirm()
const toast = useToast()

const items = ref([])
const tenants = ref([])
const tokens = ref([])
const error = ref('')
const editing = ref(false)
const saving = ref(false)
const canWrite = computed(() => hasCap('validate.write'))
const canGlobal = computed(() => session.data_scope?.type !== 'tenant')
const tokenSelectOptions = computed(() => tokenOptions(tokens.value))
const form = reactive(emptyForm())
const pageDraft = useDraftPage('validate')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'rule',
  open: editing,
  slot: () => (form.id ? `rule:${form.id}` : 'rule:new'),
  payload: () => ({
    id: form.id,
    scope: form.scope,
    scope_id: form.scope_id,
    max_tokens_limit: form.max_tokens_limit,
    temperature_min: form.temperature_min,
    temperature_max: form.temperature_max,
    top_p_min: form.top_p_min,
    top_p_max: form.top_p_max,
    allow_sse: form.allow_sse,
    allow_tools: form.allow_tools,
    allow_multimodal: form.allow_multimodal,
    status: form.status,
  }),
  title: () => (form.id ? '编辑校验规则' : '新建校验规则'),
  hint: () => form.scope || '',
  apply(payload) {
    Object.assign(form, emptyForm(), payload)
  },
})
const recordDirty = record.dirty

function emptyForm() {
  return {
    id: null,
    scope: canGlobal.value ? 'global' : 'tenant',
    scope_id: 0,
    max_tokens_limit: '',
    temperature_min: '',
    temperature_max: '',
    top_p_min: '',
    top_p_max: '',
    allow_sse: true,
    allow_tools: true,
    allow_multimodal: true,
    status: 'enabled',
  }
}

function scopeLabel(item) {
  if (item.scope === 'global') return '全平台'
  return `#${item.scope_id}`
}

function canEditRow(item) {
  if (!canWrite.value) return false
  if (item.scope === 'global' && !canGlobal.value) return false
  return true
}

function summary(item) {
  const bits = []
  if (item.max_tokens_limit) bits.push('max_tokens≤' + item.max_tokens_limit)
  if (item.temperature_min != null || item.temperature_max != null) {
    bits.push(`temperature ${item.temperature_min ?? '*'}–${item.temperature_max ?? '*'}`)
  }
  if (item.top_p_min != null || item.top_p_max != null) {
    bits.push(`top_p ${item.top_p_min ?? '*'}–${item.top_p_max ?? '*'}`)
  }
  bits.push(item.allow_sse ? 'SSE' : '禁 SSE')
  bits.push(item.allow_tools ? 'tools' : '禁 tools')
  bits.push(item.allow_multimodal ? '多模态' : '禁多模态')
  return bits.join(' · ')
}

const groups = computed(() => [
  { scope: 'global', title: '全平台默认', blurb: '所有 Key 都会走到这一档，除非被租户或 Key 覆盖。', items: items.value.filter((i) => i.scope === 'global') },
  { scope: 'tenant', title: '租户覆盖', blurb: '只作用于该租户下的请求。', items: items.value.filter((i) => i.scope === 'tenant') },
  { scope: 'token', title: 'Key 覆盖', blurb: '最细一档，只作用于这一把 Key。', items: items.value.filter((i) => i.scope === 'token') },
])

async function loadLookups() {
  if (hasCap('token.read')) {
    try { tokens.value = (await api.listTokens('active')).items || [] } catch { tokens.value = [] }
  }
}

async function load() {
  items.value = (await api.listValidatePolicies()).items || []
  await loadLookups()
}

function onScopeChange() {
  form.scope_id = 0
  if (form.scope === 'token' && tokens.value[0]) form.scope_id = tokens.value[0].id
}

function startCreate() {
  record.openFresh(() => {
    Object.assign(form, emptyForm())
    onScopeChange()
  })
}

function startEdit(item) {
  record.openFresh(() => {
    Object.assign(form, {
      id: item.id,
      scope: item.scope,
      scope_id: item.scope_id,
      max_tokens_limit: item.max_tokens_limit ?? '',
      temperature_min: item.temperature_min ?? '',
      temperature_max: item.temperature_max ?? '',
      top_p_min: item.top_p_min ?? '',
      top_p_max: item.top_p_max ?? '',
      allow_sse: item.allow_sse !== false,
      allow_tools: item.allow_tools !== false,
      allow_multimodal: item.allow_multimodal !== false,
      status: item.status,
    })
  })
}

function numOrNull(v) {
  if (v === '' || v == null) return null
  const n = Number(v)
  return Number.isFinite(n) ? n : null
}

async function save() {
  saving.value = true
  try {
    const body = {
      scope: form.scope,
      scope_id: form.scope === 'global' ? 0 : Number(form.scope_id),
      max_tokens_limit: numOrNull(form.max_tokens_limit),
      temperature_min: numOrNull(form.temperature_min),
      temperature_max: numOrNull(form.temperature_max),
      top_p_min: numOrNull(form.top_p_min),
      top_p_max: numOrNull(form.top_p_max),
      allow_sse: !!form.allow_sse,
      allow_tools: !!form.allow_tools,
      allow_multimodal: !!form.allow_multimodal,
      status: form.status,
    }
    if (form.id) await api.updateValidatePolicy(form.id, body)
    else await api.createValidatePolicy(body)
    record.settle()
    editing.value = false
    toast.success('已保存，约 2 秒内对新请求生效')
    await load()
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}

async function remove(item) {
  const label = String(item.scope_name || scopeLabel(item))
  const ok = await askConfirm({
    level: 'danger',
    title: '删除请求校验规则',
    message: `删除「${label}」的校验规则。`,
    impact: ['该范围的请求不再按这条规则校验', '不能撤销，需要时只能重新创建'],
    expect: label,
    confirmText: '确认删除',
  })
  if (!ok) return
  try {
    await api.deleteValidatePolicy(item.id)
    toast.success('已删除')
    await load()
  } catch (e) {
    toast.error(e)
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>

<style scoped>
.check-col {
  display: flex;
  flex-direction: column;
  gap: 8px;
  justify-content: center;
}
</style>
