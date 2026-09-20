<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div v-if="issued" class="alert ok">
      请立即复制明文 Key，关闭后无法再查看：
      <div class="secret-box mono">{{ issued }}</div>
      <button class="btn secondary btn-sm" type="button" @click="copyIssued">复制</button>
    </div>

    <div class="toolbar">
      <Can cap="token.issue">
        <button class="btn" type="button" @click="startCreate">签发 API Key</button>
      </Can>
      <label class="inline-filter">
        <span class="muted">状态</span>
        <select v-model="statusFilter" @change="onFilter">
          <option value="all">全部</option>
          <option value="active">仅启用</option>
          <option value="revoked">仅已吊销</option>
        </select>
      </label>
    </div>

    <form v-if="editing" class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>名称</label>
          <input v-model="form.name" required placeholder="生产调用" :disabled="!!form.id" />
        </div>
        <div>
          <label>归属租户</label>
          <select v-model.number="form.tenant_id" required :disabled="!!form.id">
            <option disabled value="0">请选择</option>
            <option v-for="t in tenants" :key="t.id" :value="t.id">{{ t.name }} ({{ t.status }})</option>
          </select>
        </div>
        <div>
          <label>过期时间（可选，空=永不过期）</label>
          <input v-model="form.expire_at" type="datetime-local" :disabled="!!form.id" />
        </div>
        <div style="grid-column: 1 / -1;">
          <label>允许的 public_model（空=不额外限制）</label>
          <input v-model="form.allowed_models_text" placeholder="demo-model, other-model" />
          <p class="muted tiny">逗号分隔。只限制这一把 Key；租户开通列表仍会生效。</p>
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">{{ form.id ? '保存' : '签发' }}</button>
      </div>
    </form>

    <table>
      <thead>
        <tr>
          <th>名称</th>
          <th>前缀</th>
          <th>状态</th>
          <th>归属租户</th>
          <th>允许模型</th>
          <th>过期时间</th>
          <th v-if="canRevoke || canIssue">操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="items.length === 0">
          <td :colspan="(canRevoke || canIssue) ? 7 : 6" class="muted">{{ emptyHint }}</td>
        </tr>
        <tr v-for="item in items" :key="item.id">
          <td>{{ item.name }}</td>
          <td class="mono">sk-{{ item.token_prefix }}…</td>
          <td><span class="badge" :class="item.status === 'active' ? 'on' : 'off'">{{ item.status }}</span></td>
          <td>{{ item.tenant_name }}</td>
          <td class="muted">{{ modelText(item) }}</td>
          <td class="muted">{{ formatTime(item.expire_at) }}</td>
          <td v-if="canRevoke || canIssue">
            <button v-if="canIssue && item.status === 'active'" class="btn link" type="button" @click="startEdit(item)">模型</button>
            <button v-if="canRevoke && item.status === 'active'" class="btn link" type="button" @click="revoke(item)">吊销</button>
            <span v-if="item.status !== 'active'" class="muted">—</span>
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

const items = ref([])
const tenants = ref([])
const error = ref('')
const notice = ref('')
const issued = ref('')
const editing = ref(false)
const saving = ref(false)
const statusFilter = ref('all')
const canRevoke = computed(() => hasCap('token.revoke'))
const canIssue = computed(() => hasCap('token.issue'))
const form = reactive({ id: null, name: '', tenant_id: 0, expire_at: '', allowed_models_text: '' })

const emptyHint = computed(() => {
  if (statusFilter.value === 'active') return '没有启用中的 API Key'
  if (statusFilter.value === 'revoked') return '没有已吊销的 API Key'
  return '还没有 API Key'
})

function formatTime(v) {
  if (!v) return '永不过期'
  return String(v).replace('T', ' ').slice(0, 19)
}

function modelText(item) {
  const list = item.allowed_models || []
  if (!list.length) return '不额外限制'
  return list.join(', ')
}

function parseModels(text) {
  return String(text || '')
    .split(/[,，\s]+/)
    .map((s) => s.trim())
    .filter(Boolean)
}

async function load() {
  const tok = await api.listTokens(statusFilter.value)
  items.value = tok.items || []
  if (hasCap('tenant.read')) {
    try {
      const ten = await api.listTenants()
      tenants.value = ten.items || []
    } catch {
      tenants.value = []
    }
  }
}

async function onFilter() {
  error.value = ''
  try {
    await load()
  } catch (e) {
    error.value = e.message
  }
}

function startCreate() {
  notice.value = ''
  issued.value = ''
  Object.assign(form, { id: null, name: '', tenant_id: tenants.value[0]?.id || 0, expire_at: '', allowed_models_text: '' })
  editing.value = true
}

function startEdit(item) {
  notice.value = ''
  issued.value = ''
  Object.assign(form, {
    id: item.id,
    name: item.name,
    tenant_id: item.tenant_id,
    expire_at: '',
    allowed_models_text: (item.allowed_models || []).join(', '),
  })
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  issued.value = ''
  try {
    if (form.id) {
      await api.updateToken(form.id, { allowed_models: parseModels(form.allowed_models_text) })
      editing.value = false
      notice.value = '已更新允许的模型，约 2 秒内对新请求生效'
      await load()
      return
    }
    const body = {
      name: form.name,
      tenant_id: form.tenant_id,
      expire_at: form.expire_at
        ? (form.expire_at.length === 16 ? form.expire_at + ':00' : form.expire_at)
        : '',
      allowed_models: parseModels(form.allowed_models_text),
    }
    const data = await api.createToken(body)
    editing.value = false
    issued.value = data.plaintext || ''
    notice.value = '已签发 API Key，明文只展示这一次'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function copyIssued() {
  try {
    await navigator.clipboard.writeText(issued.value)
    notice.value = '已复制到剪贴板'
  } catch {
    notice.value = '请手动复制'
  }
}

async function revoke(item) {
  if (!confirm(`吊销 API Key「${item.name}」(sk-${item.token_prefix}…) 后立即失效，确定？`)) return
  error.value = ''
  notice.value = ''
  try {
    await api.revokeToken(item.id)
    notice.value = '已吊销'
    await load()
  } catch (e) {
    error.value = e.message
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
