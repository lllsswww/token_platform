<template>
  <section class="card">
    <p class="lead tight">
      消费预算限制自然月内从<strong>同一租户钱包</strong>能花多少钱，不是第二次开户。
      可按租户、API Key 或成员设置；超限可选拒绝或仅告警。
    </p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="toolbar">
      <Can cap="budget.write">
        <button class="btn" type="button" @click="startCreate">新建预算</button>
      </Can>
    </div>

    <form v-if="editing" class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>维度</label>
          <select v-model="form.scope" :disabled="!!form.id" @change="onScopeChange">
            <option value="tenant">租户月额度</option>
            <option value="token">API Key 月额度</option>
            <option value="member">成员月额度</option>
          </select>
        </div>
        <div v-if="form.scope === 'tenant'">
          <label>租户</label>
          <TenantSelect v-model="form.scope_id" :tenants="tenants" required number placeholder="请选择租户" />
        </div>
        <div v-else-if="form.scope === 'token'">
          <label>API Key</label>
          <SearchSelect v-model="form.scope_id" :options="tokenSelectOptions" required number placeholder="请选择 API Key" search-placeholder="搜索 API Key" />
        </div>
        <div v-else>
          <label>成员</label>
          <SearchSelect v-model="form.scope_id" :options="memberSelectOptions" required number placeholder="请选择成员" search-placeholder="搜索成员" />
        </div>
        <div v-if="form.scope !== 'tenant' && canPickTenant">
          <label>所属租户</label>
          <TenantSelect v-model="form.tenant_id" :tenants="tenants" required number placeholder="请选择租户" />
        </div>
        <div>
          <label>每月金额上限</label>
          <input v-model="form.limit_amount" type="text" required placeholder="例如 1000.00" />
        </div>
        <div>
          <label>超限动作</label>
          <select v-model="form.action">
            <option value="deny">拒绝请求</option>
            <option value="warn">仅告警</option>
          </select>
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="enabled">启用</option>
            <option value="disabled">停用</option>
          </select>
        </div>
      </div>
      <p class="muted" style="margin: 10px 0 0; font-size: 13px;">周期固定为自然月。扣费仍走租户账户，预算只卡 Key/成员/租户的当月花费。</p>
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
          <th>上限</th>
          <th>本月已用</th>
          <th>动作</th>
          <th>状态</th>
          <th v-if="canWrite">操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="items.length === 0">
          <td :colspan="canWrite ? 8 : 7" class="muted">还没有消费预算。未配置时不会按金额拦请求。</td>
        </tr>
        <tr v-for="item in items" :key="item.id">
          <td>{{ scopeLabel(item.scope) }}</td>
          <td>{{ item.scope_name || ('#' + item.scope_id) }}</td>
          <td>自然月</td>
          <td class="mono">{{ item.limit_amount }}</td>
          <td class="mono">{{ item.spent || '0.00000000' }}</td>
          <td>{{ item.action === 'warn' ? '告警' : '拒绝' }}</td>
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
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import TenantSelect from '../components/TenantSelect.vue'
import SearchSelect from '../components/SearchSelect.vue'
import { tokenOptions } from '../select-options'

const items = ref([])
const tenants = ref([])
const tokens = ref([])
const members = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const canWrite = computed(() => hasCap('budget.write'))
const portal = computed(() => session.data_scope?.type === 'tenant')
const canPickTenant = computed(() => hasCap('tenant.read') && !portal.value)
const tokenSelectOptions = computed(() => tokenOptions(tokens.value))
const memberSelectOptions = computed(() => (members.value || []).map((m) => ({
  value: m.user_id || m.id,
  label: m.display_name || m.email || m.name || `用户 #${m.user_id || m.id}`,
  search: `${m.user_id || m.id} ${m.display_name || ''} ${m.email || ''} ${m.name || ''}`,
})))
const form = reactive(emptyForm())

function emptyForm() {
  return { id: null, scope: 'tenant', scope_id: 0, tenant_id: 0, limit_amount: '1000', action: 'deny', status: 'enabled' }
}

function scopeLabel(scope) {
  return { tenant: '租户', token: 'API Key', member: '成员' }[scope] || scope
}

async function loadLookups() {
  if (hasCap('tenant.read')) {
    try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
  }
  if (hasCap('token.read')) {
    try { tokens.value = (await api.listTokens('active')).items || [] } catch { tokens.value = [] }
  }
  if (hasCap('member.read')) {
    try { members.value = (await api.listMembers()).items || [] } catch { members.value = [] }
  }
}

async function load() {
  const data = await api.listSpendBudgets()
  items.value = data.items || []
  await loadLookups()
}

function onScopeChange() {
  form.scope_id = 0
  if (form.scope === 'tenant' && tenants.value[0]) form.scope_id = tenants.value[0].id
  if (form.scope === 'token' && tokens.value[0]) form.scope_id = tokens.value[0].id
  if (form.scope === 'member' && members.value[0]) form.scope_id = members.value[0].user_id || members.value[0].id
  if (portal.value) form.tenant_id = session.data_scope?.tenant_id || 0
  else if (tenants.value[0]) form.tenant_id = tenants.value[0].id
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
    tenant_id: item.tenant_id,
    limit_amount: item.limit_amount,
    action: item.action || 'deny',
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
      limit_amount: String(form.limit_amount).trim(),
      action: form.action,
      status: form.status,
    }
    if (form.scope === 'tenant') body.tenant_id = Number(form.scope_id)
    else body.tenant_id = Number(form.tenant_id || session.data_scope?.tenant_id || 0)
    if (form.id) await api.updateSpendBudget(form.id, body)
    else await api.createSpendBudget(body)
    editing.value = false
    notice.value = '已保存'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function remove(item) {
  if (!confirm(`删除「${item.scope_name || item.scope_id}」的月消费预算？`)) return
  error.value = ''
  try {
    await api.deleteSpendBudget(item.id)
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
