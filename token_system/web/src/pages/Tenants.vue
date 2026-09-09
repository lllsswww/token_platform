<template>
  <section class="card">
    <h1>租户</h1>
    <p class="lead">一个租户可以有多把 Key。停用后其下 Token 全部不可用。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="row" style="margin-bottom: 16px;">
      <button class="btn" type="button" @click="startCreate">新建租户</button>
    </div>

    <form v-if="editing" class="card" style="box-shadow:none; border:1px solid var(--line); padding:16px; margin-bottom:16px;" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>名称</label>
          <input v-model="form.name" required placeholder="默认租户" />
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="active">启用</option>
            <option value="disabled">停用</option>
          </select>
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>

    <table>
      <thead>
        <tr>
          <th>名称</th>
          <th>状态</th>
          <th>操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="items.length === 0">
          <td colspan="3" class="muted">还没有租户</td>
        </tr>
        <tr v-for="item in items" :key="item.id">
          <td>{{ item.name }}</td>
          <td><span class="badge" :class="item.status === 'active' ? 'on' : 'off'">{{ item.status === 'active' ? '启用' : '停用' }}</span></td>
          <td>
            <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
            <button class="btn link" type="button" @click="toggle(item)">{{ item.status === 'active' ? '停用' : '启用' }}</button>
          </td>
        </tr>
      </tbody>
    </table>
  </section>
</template>

<script setup>
import { onMounted, reactive, ref } from 'vue'
import { api } from '../api'

const items = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const form = reactive({ id: null, name: '', status: 'active' })

async function load() {
  error.value = ''
  const data = await api.listTenants()
  items.value = data.items || []
}

function startCreate() {
  notice.value = ''
  Object.assign(form, { id: null, name: '', status: 'active' })
  editing.value = true
}

function startEdit(item) {
  notice.value = ''
  Object.assign(form, { id: item.id, name: item.name, status: item.status })
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const body = { name: form.name, status: form.status }
    if (form.id) await api.updateTenant(form.id, body)
    else await api.createTenant(body)
    editing.value = false
    notice.value = '已保存'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function toggle(item) {
  const next = item.status === 'active' ? 'disabled' : 'active'
  const tip = next === 'disabled' ? `停用租户「${item.name}」后其下 Key 立即不可用，确定？` : `启用租户「${item.name}」？`
  if (!confirm(tip)) return
  error.value = ''
  notice.value = ''
  try {
    await api.updateTenant(item.id, { name: item.name, status: next })
    notice.value = next === 'disabled' ? '已停用' : '已启用'
    await load()
  } catch (e) {
    error.value = e.message
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
