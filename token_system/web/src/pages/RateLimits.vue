<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>

    <div class="toolbar">
      <Can cap="ratelimit.write">
        <button class="btn" type="button" @click="startCreate">新建规则</button>
      </Can>
    </div>

    <DraftFormModal
      :track="record"
      :open="editing"
      :title="form.id ? '编辑限流规则' : '新建限流规则'"
      subtitle="同一维度、指标和模型只能有一条规则；保存后约 2 秒内对新请求生效。"
      label="限流规则"
      wide
      :dirty="recordDirty"
      :resumed="formResumed"
    >
    <form class="inset-form" @submit.prevent="save">
      <div class="hint-row">同一维度、指标和模型（或接口）只能有一条规则。Key×Model、用户、接口与全平台规则同时生效。</div>
      <div class="grid2">
        <div>
          <label>维度</label>
          <select v-model="form.scope" :disabled="!!form.id" @change="onScopeChange">
            <option v-if="canGlobal" value="global">全平台默认</option>
            <option v-if="canGlobal" value="api">接口</option>
            <option value="tenant">租户</option>
            <option value="tenant_model">租户 × 模型</option>
            <option value="user">用户</option>
            <option value="token">API Key</option>
            <option value="token_model">Key × 模型</option>
          </select>
        </div>
        <div>
          <label>指标</label>
          <select v-model="form.metric" @change="onMetricChange">
            <option value="rpm">RPM · 每分钟请求数</option>
            <option value="qps">QPS · 每秒请求数</option>
            <option value="tpm">TPM · 每分钟 Token 数（按 max_tokens 预估）</option>
            <option value="concurrency">并发 · 同时进行中的请求</option>
          </select>
        </div>
        <div v-if="form.scope === 'tenant' || form.scope === 'tenant_model'">
          <label>租户</label>
          <TenantSelect v-model="form.scope_id" :tenants="tenants" required number placeholder="请选择租户" />
        </div>
        <div v-if="form.scope === 'token' || form.scope === 'token_model'">
          <label>API Key</label>
          <SearchSelect v-model="form.scope_id" :options="tokenSelectOptions" required number placeholder="请选择 API Key" search-placeholder="搜索 API Key" />
        </div>
        <div v-if="form.scope === 'user'">
          <label>用户</label>
          <SearchSelect v-model="form.scope_id" :options="userSelectOptions" required number placeholder="请选择用户" search-placeholder="搜索用户" />
        </div>
        <div v-if="needsModel">
          <label>模型</label>
          <input v-model="form.public_model" required list="rate-model-options" placeholder="例如 gpt-4o" />
          <datalist id="rate-model-options">
            <option v-for="name in modelNames" :key="name" :value="name" />
          </datalist>
        </div>
        <div v-if="form.scope === 'api'">
          <label>接口</label>
          <select v-model="form.api_path" required>
            <option value="/v1/chat/completions">/v1/chat/completions</option>
            <option value="/v1/completions">/v1/completions</option>
            <option value="/v1/embeddings">/v1/embeddings</option>
          </select>
        </div>
        <div>
          <label>算法</label>
          <select v-model="form.algo" :disabled="form.metric === 'concurrency'">
            <option value="fixed">固定窗口</option>
            <option value="sliding">滑动窗口</option>
            <option value="token_bucket">令牌桶</option>
          </select>
        </div>
        <div v-if="form.metric !== 'concurrency'">
          <label>窗口（秒）</label>
          <input v-model.number="form.window" type="number" min="1" max="3600" :placeholder="String(defaultWindow(form.metric))" />
        </div>
        <div>
          <label>超限动作</label>
          <select v-model="form.action">
            <option value="deny">拒绝 · 429</option>
            <option value="queue">短排队</option>
            <option value="degrade">降级到其他模型</option>
          </select>
        </div>
        <div v-if="form.action === 'queue'">
          <label>最长等待（毫秒，≤ 2000）</label>
          <input v-model.number="form.max_wait_ms" type="number" min="1" max="2000" required placeholder="200" />
        </div>
        <div v-if="form.action === 'degrade'">
          <label>降级目标模型</label>
          <input v-model="form.degrade_to" required list="rate-model-options" placeholder="低成本 public_model" />
        </div>
        <div v-if="form.action === 'degrade'">
          <label>优先级（数字大的优先）</label>
          <input v-model.number="form.priority" type="number" placeholder="0" />
        </div>
        <div>
          <label>阈值（正整数）</label>
          <input v-model.number="form.threshold" type="number" min="1" required placeholder="例如 60" />
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="enabled">启用</option>
            <option value="disabled">停用</option>
          </select>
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
            <th>指标</th>
            <th>算法</th>
            <th>动作</th>
            <th>阈值</th>
            <th>降级目标</th>
            <th>状态</th>
            <th v-if="canWrite">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="group.items.length === 0">
            <td :colspan="canWrite ? 8 : 7" class="muted">暂无规则，这一档不限制</td>
          </tr>
          <tr v-for="item in group.items" :key="item.id">
            <td>{{ item.scope_name || scopeLabel(item) }}</td>
            <td>{{ metricLabel(item.metric) }}</td>
            <td>{{ algoLabel(item) }}</td>
            <td>{{ actionLabel(item.action) }}</td>
            <td class="mono">{{ item.threshold }}</td>
            <td class="mono">{{ item.action === 'degrade' ? (item.degrade_to || '—') : '—' }}</td>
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
const members = ref([])
const users = ref([])
const modelNames = ref([])
const error = ref('')
const editing = ref(false)
const saving = ref(false)
const canWrite = computed(() => hasCap('ratelimit.write'))
const canGlobal = computed(() => session.data_scope?.type !== 'tenant')
const tokenSelectOptions = computed(() => tokenOptions(tokens.value))
const userSelectOptions = computed(() => {
  if (users.value.length) {
    return users.value.map((u) => ({
      value: u.id,
      label: u.email || u.name || String(u.id),
      search: `${u.id} ${u.name || ''} ${u.email || ''}`,
    }))
  }
  return members.value.map((m) => ({
    value: m.user_id,
    label: m.email || m.display_name || String(m.user_id),
    search: `${m.user_id} ${m.email || ''} ${m.display_name || ''}`,
  }))
})
const form = reactive(emptyForm())
const pageDraft = useDraftPage('rate-limits')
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
    metric: form.metric,
    threshold: form.threshold,
    status: form.status,
    public_model: form.public_model,
    api_path: form.api_path,
    algo: form.algo,
    action: form.action,
    degrade_to: form.degrade_to,
    window: form.window,
    max_wait_ms: form.max_wait_ms,
    priority: form.priority,
  }),
  title: () => (form.id ? '编辑限流规则' : '新建限流规则'),
  hint: () => form.public_model || form.scope || '',
  apply(payload) {
    Object.assign(form, emptyForm(), payload)
  },
})
const recordDirty = record.dirty
const needsModel = computed(() => form.scope === 'tenant_model' || form.scope === 'token_model')

function emptyForm() {
  return {
    id: null,
    scope: canGlobal.value ? 'global' : 'tenant',
    scope_id: 0,
    metric: 'rpm',
    threshold: 60,
    status: 'enabled',
    public_model: '',
    api_path: '/v1/chat/completions',
    algo: 'fixed',
    action: 'deny',
    degrade_to: '',
    window: 60,
    max_wait_ms: 200,
    priority: 0,
  }
}

function defaultWindow(metric) {
  return metric === 'qps' ? 1 : 60
}

function metricLabel(m) {
  return { rpm: 'RPM', qps: 'QPS', tpm: 'TPM', concurrency: '并发' }[m] || m
}

function algoLabel(item) {
  if (item.metric === 'concurrency') return '计数'
  const name = { fixed: '固定窗口', sliding: '滑动窗口', token_bucket: '令牌桶' }[item.algo] || item.algo || '固定窗口'
  return item.window ? `${name} · ${item.window}s` : name
}

function actionLabel(action) {
  return { deny: '拒绝', queue: '短排队', degrade: '降级' }[action] || '拒绝'
}

function scopeLabel(item) {
  if (item.scope === 'global') return '全平台'
  if (item.scope === 'api') return item.public_model || '接口'
  if (item.public_model) return `#${item.scope_id} · ${item.public_model}`
  return `#${item.scope_id}`
}

function canEditRow(item) {
  if (!canWrite.value) return false
  if ((item.scope === 'global' || item.scope === 'api') && !canGlobal.value) return false
  return true
}

const groups = computed(() => [
  { scope: 'global', title: '全平台默认', blurb: '所有 Key 都会走到这一档，除非被租户或 Key 覆盖。', items: items.value.filter((i) => i.scope === 'global') },
  { scope: 'api', title: '接口', blurb: '按请求路径计数，例如 /v1/chat/completions。', items: items.value.filter((i) => i.scope === 'api') },
  { scope: 'tenant', title: '租户覆盖', blurb: '只作用于该租户下的请求。', items: items.value.filter((i) => i.scope === 'tenant') },
  { scope: 'tenant_model', title: '租户 × 模型', blurb: '只作用于该租户调用某一个对外模型。', items: items.value.filter((i) => i.scope === 'tenant_model') },
  { scope: 'user', title: '用户', blurb: '按 Key 所属用户计数。', items: items.value.filter((i) => i.scope === 'user') },
  { scope: 'token', title: 'Key 覆盖', blurb: '只作用于这一把 Key。', items: items.value.filter((i) => i.scope === 'token') },
  { scope: 'token_model', title: 'Key × 模型', blurb: '只作用于这一把 Key 调用某一个对外模型。', items: items.value.filter((i) => i.scope === 'token_model') },
])

async function loadLookups() {
  if (hasCap('token.read')) {
    try { tokens.value = (await api.listTokens('active')).items || [] } catch { tokens.value = [] }
  }
  if (hasCap('member.read')) {
    try { members.value = (await api.listMembers()).items || [] } catch { members.value = [] }
  }
  if (hasCap('iam.read') && canGlobal.value) {
    try { users.value = (await api.listUsers()).items || [] } catch { users.value = [] }
  }
  if (hasCap('route.read')) {
    try {
      const rows = (await api.listRoutes()).items || []
      const names = new Set()
      for (const row of rows) {
        const name = String(row.public_model || '').trim()
        if (name) names.add(name)
      }
      modelNames.value = [...names].sort()
    } catch { modelNames.value = [] }
  }
}

async function load() {
  const list = await api.listRateLimits()
  items.value = list.items || []
  await loadLookups()
}

function onScopeChange() {
  form.scope_id = 0
  form.public_model = ''
  if ((form.scope === 'token' || form.scope === 'token_model') && tokens.value[0]) form.scope_id = tokens.value[0].id
  const people = userSelectOptions.value
  if (form.scope === 'user' && people[0]) form.scope_id = people[0].value
}

function onMetricChange() {
  if (form.metric === 'concurrency') form.algo = 'fixed'
  if (!form.window || form.window === 1 || form.window === 60) form.window = defaultWindow(form.metric)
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
      metric: item.metric,
      threshold: item.threshold,
      status: item.status,
      public_model: item.scope === 'api' ? '' : (item.public_model || ''),
      api_path: item.scope === 'api' ? (item.public_model || '/v1/chat/completions') : '/v1/chat/completions',
      algo: item.metric === 'concurrency' ? 'fixed' : (item.algo || 'fixed'),
      action: item.action || 'deny',
      degrade_to: item.degrade_to || '',
      window: item.window || defaultWindow(item.metric),
      max_wait_ms: item.max_wait_ms || 200,
      priority: item.priority ?? 0,
    })
  })
}

function scopeNeedsID(scope) {
  return scope !== 'global' && scope !== 'api'
}

async function save() {
  saving.value = true
  try {
    const body = {
      scope: form.scope,
      scope_id: scopeNeedsID(form.scope) ? Number(form.scope_id) : 0,
      metric: form.metric,
      threshold: Number(form.threshold),
      status: form.status,
      public_model: form.scope === 'api' ? form.api_path : (needsModel.value ? String(form.public_model || '').trim() : ''),
      algo: form.metric === 'concurrency' ? 'fixed' : form.algo,
      action: form.action,
      degrade_to: form.action === 'degrade' ? String(form.degrade_to || '').trim() : '',
      window: form.metric === 'concurrency' ? 0 : Number(form.window || 0),
      max_wait_ms: form.action === 'queue' ? Number(form.max_wait_ms) : 0,
      priority: Number(form.priority || 0),
    }
    if (form.id) await api.updateRateLimit(form.id, body)
    else await api.createRateLimit(body)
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
    title: '删除限流规则',
    message: `删除「${label}」的 ${metricLabel(item.metric)} 规则。`,
    impact: ['该范围不再受这条限流规则约束', '不能撤销，需要时只能重新创建'],
    expect: label,
    confirmText: '确认删除',
  })
  if (!ok) return
  try {
    await api.deleteRateLimit(item.id)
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
