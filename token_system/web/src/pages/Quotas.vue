<template>
  <section class="card">
    <p class="lead tight">
      配额管一段时间里能打多少次，不是钱。本阶段按<strong>自然月请求次数</strong>计数。
      额度 0 或不配 = 不限制。上游失败会把本次预扣还回去。
    </p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="toolbar">
      <Can cap="quota.write">
        <button class="btn" type="button" @click="startCreate">新建配额</button>
      </Can>
    </div>

    <form v-if="editing" class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>维度</label>
          <select v-model="form.scope" :disabled="!!form.id" @change="onScopeChange">
            <option value="tenant">租户月额度</option>
            <option value="token">API Key 月额度</option>
          </select>
        </div>
        <div v-if="form.scope === 'tenant'">
          <label>租户</label>
          <TenantSelect v-model="form.scope_id" :tenants="tenants" required number placeholder="请选择租户" />
        </div>
        <div v-else>
          <label>API Key</label>
          <SearchSelect v-model="form.scope_id" :options="tokenSelectOptions" required number placeholder="请选择 API Key" search-placeholder="搜索 API Key" />
        </div>
        <div>
          <label>每月请求上限</label>
          <input v-model.number="form.limit_value" type="number" min="1" required placeholder="例如 10000" />
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="enabled">启用</option>
            <option value="disabled">停用</option>
          </select>
        </div>
      </div>
      <p class="muted" style="margin: 10px 0 0; font-size: 13px;">周期固定为自然月。API Key 未配置时沿用租户额度。</p>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>

    <table>
      <thead>
        <tr>
          <th>维度</th>
          <th>对象</th>
          <th>周期</th>
          <th>上限（次）</th>
          <th>状态</th>
          <th v-if="canWrite">操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="items.length === 0">
          <td :colspan="canWrite ? 6 : 5" class="muted">还没有配额。未配置的租户不会被拦住。</td>
        </tr>
        <tr v-for="item in items" :key="item.id">
          <td>{{ item.scope === 'token' ? 'API Key' : '租户' }}</td>
          <td>{{ item.scope_name || ('#' + item.scope_id) }}</td>
          <td>自然月</td>
          <td class="mono">{{ item.limit_value }}</td>
          <td><span class="badge" :class="item.status === 'enabled' ? 'on' : 'off'">{{ item.status === 'enabled' ? '启用' : '停用' }}</span></td>
          <td v-if="canWrite">
            <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
            <button class="btn link" type="button" @click="remove(item)">删除</button>
          </td>
        </tr>
      </tbody>
    </table>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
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
const canWrite = computed(() => hasCap('quota.write'))
const tokenSelectOptions = computed(() => tokenOptions(tokens.value))
const form = reactive(emptyForm())

function emptyForm() {
  return { id: null, scope: 'tenant', scope_id: 0, limit_value: 10000, status: 'enabled' }
}

async function loadLookups() {
  if (hasCap('tenant.read')) {
    try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
  }
  if (hasCap('token.read')) {
    try { tokens.value = (await api.listTokens('active')).items || [] } catch { tokens.value = [] }
  }
}

async function load() {
  const data = await api.listQuotas()
  items.value = data.items || []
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
    limit_value: item.limit_value,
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
      scope_id: Number(form.scope_id),
      period: 'monthly',
      limit_value: Number(form.limit_value),
      status: form.status,
    }
    if (form.id) await api.updateQuota(form.id, body)
    else await api.createQuota(body)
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
  if (!confirm(`删除「${item.scope_name}」的月配额？`)) return
  error.value = ''
  try {
    await api.deleteQuota(item.id)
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
