<template>
  <section class="card">
    <p class="lead tight">
      瞬时峰值用限流拦住。阈值全部来自配置，未配置即不限制。
      当前合并方式：<strong>{{ combineLabel }}</strong>。
    </p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="toolbar">
      <Can cap="ratelimit.write">
        <button class="btn" type="button" @click="startCreate">新建规则</button>
      </Can>
    </div>

    <form v-if="editing" class="inset-form" @submit.prevent="save">
      <div class="hint-row">规则按「维度 + 指标」唯一。同一租户不要重复建两条 RPM。</div>
      <div class="grid2">
        <div>
          <label>维度</label>
          <select v-model="form.scope" :disabled="!!form.id" @change="onScopeChange">
            <option v-if="canGlobal" value="global">全平台默认</option>
            <option value="tenant">租户</option>
            <option value="token">API Key</option>
          </select>
        </div>
        <div>
          <label>指标</label>
          <select v-model="form.metric">
            <option value="rpm">RPM · 每分钟请求数</option>
            <option value="tpm">TPM · 每分钟 Token 数（按 max_tokens 预估）</option>
            <option value="concurrency">并发 · 同时进行中的请求</option>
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
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>

    <div v-for="group in groups" :key="group.scope" class="cap-group" style="margin-bottom: 14px;">
      <h2>{{ group.title }}</h2>
      <p class="muted" style="margin: 0 0 10px; font-size: 13px;">{{ group.blurb }}</p>
      <table>
        <thead>
          <tr>
            <th>对象</th>
            <th>指标</th>
            <th>阈值</th>
            <th>状态</th>
            <th v-if="canWrite">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="group.items.length === 0">
            <td :colspan="canWrite ? 5 : 4" class="muted">暂无规则，这一档不限制</td>
          </tr>
          <tr v-for="item in group.items" :key="item.id">
            <td>{{ item.scope_name || scopeLabel(item) }}</td>
            <td>{{ metricLabel(item.metric) }}</td>
            <td class="mono">{{ item.threshold }}</td>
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
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import TenantSelect from '../components/TenantSelect.vue'
import SearchSelect from '../components/SearchSelect.vue'
import { tokenOptions } from '../select-options'

const items = ref([])
const tenants = ref([])
const tokens = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const combine = ref('inherit')
const canWrite = computed(() => hasCap('ratelimit.write'))
const canGlobal = computed(() => session.data_scope?.type !== 'tenant')
const combineLabel = computed(() => combine.value === 'stricter' ? '更严的那档同时生效' : 'Key 覆盖租户，租户覆盖全局')
const tokenSelectOptions = computed(() => tokenOptions(tokens.value))
const form = reactive(emptyForm())

function emptyForm() {
  return { id: null, scope: canGlobal.value ? 'global' : 'tenant', scope_id: 0, metric: 'rpm', threshold: 60, status: 'enabled' }
}

function metricLabel(m) {
  return { rpm: 'RPM', tpm: 'TPM', concurrency: '并发' }[m] || m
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

const groups = computed(() => [
  { scope: 'global', title: '全平台默认', blurb: '所有 Key 都会走到这一档，除非被租户或 Key 覆盖。', items: items.value.filter((i) => i.scope === 'global') },
  { scope: 'tenant', title: '租户覆盖', blurb: '只作用于该租户下的请求。', items: items.value.filter((i) => i.scope === 'tenant') },
  { scope: 'token', title: 'Key 覆盖', blurb: '最细一档，只作用于这一把 Key。', items: items.value.filter((i) => i.scope === 'token') },
])

async function loadLookups() {
  if (hasCap('tenant.read')) {
    try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
  }
  if (hasCap('token.read')) {
    try { tokens.value = (await api.listTokens('active')).items || [] } catch { tokens.value = [] }
  }
}

async function load() {
  const [list, meta] = await Promise.all([
    api.listRateLimits(),
    api.admissionMeta().catch(() => ({ limit_combine: 'inherit' })),
  ])
  items.value = list.items || []
  combine.value = meta.limit_combine || 'inherit'
  await loadLookups()
}

function onScopeChange() {
  form.scope_id = 0
  if (form.scope === 'tenant' && tenants.value[0]) form.scope_id = tenants.value[0].id
  if (form.scope === 'token' && tokens.value[0]) form.scope_id = tokens.value[0].id
}

function startCreate() {
  notice.value = ''
  Object.assign(form, emptyForm())
  onScopeChange()
  editing.value = true
}

function startEdit(item) {
  notice.value = ''
  Object.assign(form, {
    id: item.id,
    scope: item.scope,
    scope_id: item.scope_id,
    metric: item.metric,
    threshold: item.threshold,
    status: item.status,
  })
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const body = {
      scope: form.scope,
      scope_id: form.scope === 'global' ? 0 : Number(form.scope_id),
      metric: form.metric,
      threshold: Number(form.threshold),
      status: form.status,
    }
    if (form.id) await api.updateRateLimit(form.id, body)
    else await api.createRateLimit(body)
    editing.value = false
    notice.value = '已保存，约 2 秒内对新请求生效'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function remove(item) {
  if (!confirm(`删除「${item.scope_name || scopeLabel(item)}」的 ${metricLabel(item.metric)} 规则？`)) return
  error.value = ''
  try {
    await api.deleteRateLimit(item.id)
    notice.value = '已删除'
    await load()
  } catch (e) {
    error.value = e.message
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
