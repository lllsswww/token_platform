<template>
  <section class="card">
    <h1>映射</h1>
    <p class="lead">对外模型名绑定到某条渠道；查找路径始终是 model → mapping → channel。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="row" style="margin-bottom: 16px;">
      <button class="btn" type="button" @click="startCreate">新建映射</button>
    </div>

    <form v-if="editing" class="card" style="box-shadow:none; border:1px solid var(--line); padding:16px; margin-bottom:16px;" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>对外模型名 public_model</label>
          <input v-model="form.public_model" required placeholder="demo-model" />
        </div>
        <div>
          <label>上游模型名 upstream_model</label>
          <input v-model="form.upstream_model" required placeholder="可与对外名不同" />
        </div>
        <div>
          <label>渠道</label>
          <select v-model.number="form.channel_id" required>
            <option disabled value="0">请选择</option>
            <option v-for="ch in channels" :key="ch.id" :value="ch.id">{{ ch.name }} ({{ ch.status }})</option>
          </select>
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="enabled">enabled</option>
            <option value="disabled">disabled</option>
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
          <th>对外模型</th>
          <th>渠道</th>
          <th>上游模型</th>
          <th>状态</th>
          <th>操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="items.length === 0">
          <td colspan="5" class="muted">还没有映射</td>
        </tr>
        <tr v-for="item in items" :key="item.id">
          <td class="mono">{{ item.public_model }}</td>
          <td>{{ item.channel_name }}</td>
          <td class="mono">{{ item.upstream_model }}</td>
          <td><span class="badge" :class="item.status === 'enabled' ? 'on' : 'off'">{{ item.status }}</span></td>
          <td>
            <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
            <button class="btn link" type="button" @click="remove(item)">删除</button>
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
const channels = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const form = reactive({
  id: null,
  public_model: '',
  upstream_model: '',
  channel_id: 0,
  status: 'enabled',
})

async function load() {
  const [routes, ch] = await Promise.all([api.listRoutes(), api.listChannels()])
  items.value = routes.items || []
  channels.value = ch.items || []
}

function startCreate() {
  notice.value = ''
  Object.assign(form, { id: null, public_model: '', upstream_model: '', channel_id: 0, status: 'enabled' })
  editing.value = true
}

function startEdit(item) {
  notice.value = ''
  Object.assign(form, {
    id: item.id,
    public_model: item.public_model,
    upstream_model: item.upstream_model,
    channel_id: item.channel_id,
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
      public_model: form.public_model,
      upstream_model: form.upstream_model,
      channel_id: form.channel_id,
      status: form.status,
    }
    if (form.id) await api.updateRoute(form.id, body)
    else await api.createRoute(body)
    editing.value = false
    notice.value = '已保存，网关将在数秒内拉取新快照'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function remove(item) {
  if (!confirm(`删除映射「${item.public_model}」？`)) return
  error.value = ''
  notice.value = ''
  try {
    await api.deleteRoute(item.id)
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
