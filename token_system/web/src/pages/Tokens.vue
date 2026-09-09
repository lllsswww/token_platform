<template>
  <section class="card">
    <h1>Token</h1>
    <p class="lead">签发平台 Key。明文只出现一次；列表只显示前缀。吊销后新请求立即失败。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div v-if="issued" class="alert ok">
      请立即复制明文 Key，关闭后无法再查看：
      <div class="secret-box mono">{{ issued }}</div>
      <button class="btn secondary" type="button" @click="copyIssued">复制</button>
    </div>

    <div class="row" style="margin-bottom: 16px;">
      <button class="btn" type="button" @click="startCreate">签发 Token</button>
      <label class="row" style="margin:0; gap:8px;">
        <span class="muted">状态</span>
        <select v-model="statusFilter" style="width:auto; min-width:140px;" @change="onFilter">
          <option value="all">全部</option>
          <option value="active">仅启用</option>
          <option value="revoked">仅已吊销</option>
        </select>
      </label>
    </div>

    <form v-if="editing" class="card" style="box-shadow:none; border:1px solid var(--line); padding:16px; margin-bottom:16px;" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>名称</label>
          <input v-model="form.name" required placeholder="生产调用" />
        </div>
        <div>
          <label>归属租户</label>
          <select v-model.number="form.tenant_id" required>
            <option disabled value="0">请选择</option>
            <option v-for="t in tenants" :key="t.id" :value="t.id">{{ t.name }} ({{ t.status }})</option>
          </select>
        </div>
        <div>
          <label>过期时间（可选，空=永不过期）</label>
          <input v-model="form.expire_at" type="datetime-local" />
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">签发</button>
      </div>
    </form>

    <table>
      <thead>
        <tr>
          <th>名称</th>
          <th>前缀</th>
          <th>状态</th>
          <th>归属租户</th>
          <th>过期时间</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="items.length === 0">
          <td colspan="5" class="muted">{{ emptyHint }}</td>
        </tr>
        <tr v-for="item in items" :key="item.id">
          <td>{{ item.name }}</td>
          <td class="mono">sk-{{ item.token_prefix }}…</td>
          <td><span class="badge" :class="item.status === 'active' ? 'on' : 'off'">{{ item.status }}</span></td>
          <td>{{ item.tenant_name }}</td>
          <td>
            <span class="muted">{{ formatTime(item.expire_at) }}</span>
            <button v-if="item.status === 'active'" class="btn link" type="button" @click="revoke(item)">吊销</button>
          </td>
        </tr>
      </tbody>
    </table>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'

const items = ref([])
const tenants = ref([])
const error = ref('')
const notice = ref('')
const issued = ref('')
const editing = ref(false)
const saving = ref(false)
const statusFilter = ref('all')
const form = reactive({ name: '', tenant_id: 0, expire_at: '' })

const emptyHint = computed(() => {
  if (statusFilter.value === 'active') return '没有启用中的 Token'
  if (statusFilter.value === 'revoked') return '没有已吊销的 Token'
  return '还没有 Token'
})

function formatTime(v) {
  if (!v) return '永不过期'
  return String(v).replace('T', ' ').slice(0, 19)
}

async function load() {
  const [tok, ten] = await Promise.all([api.listTokens(statusFilter.value), api.listTenants()])
  items.value = tok.items || []
  tenants.value = ten.items || []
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
  Object.assign(form, { name: '', tenant_id: tenants.value[0]?.id || 0, expire_at: '' })
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  issued.value = ''
  try {
    const body = {
      name: form.name,
      tenant_id: form.tenant_id,
      expire_at: form.expire_at
        ? (form.expire_at.length === 16 ? form.expire_at + ':00' : form.expire_at)
        : '',
    }
    const data = await api.createToken(body)
    editing.value = false
    issued.value = data.plaintext || ''
    notice.value = '已签发，明文只展示这一次'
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
  if (!confirm(`吊销 Token「${item.name}」(sk-${item.token_prefix}…) 后立即失效，确定？`)) return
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
