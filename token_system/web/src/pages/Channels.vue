<template>
  <section class="card">
    <p class="lead tight">上游地址、探活路径与密钥全部来自配置。自建推理入口登记为 <span class="mono">self_hosted</span>（如 <span class="mono">http://127.0.0.1:18090/v1</span>）。AI 平台登记为普通 OpenAI 渠道（<span class="mono">http://127.0.0.1:8085/v1</span>，探活 <span class="mono">/healthz</span>）。网关没有按类型写死的分支。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="toolbar">
      <Can cap="channel.write">
        <button class="btn" type="button" @click="startCreate">新建渠道</button>
      </Can>
    </div>

    <form v-if="editing" class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>名称</label>
          <input v-model="form.name" required placeholder="local-vllm" />
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="enabled">启用</option>
            <option value="offline">下架</option>
            <option value="disabled">停用</option>
          </select>
        </div>
        <div style="grid-column: 1 / -1;">
          <label>Base URL</label>
          <input v-model="form.base_url" required placeholder="http://127.0.0.1:18080/v1" />
        </div>
        <div>
          <label>上游密钥{{ form.id ? '（留空则不修改）' : '' }}</label>
          <input v-model="form.credential" :required="!form.id" :placeholder="form.id ? '••••••••' : 'sk-...'" type="password" autocomplete="new-password" />
        </div>
        <div>
          <label>渠道类型</label>
          <select v-model="form.channel_type">
            <option value="openai_compat">openai_compat</option>
            <option value="self_hosted">self_hosted</option>
            <option value="custom">custom</option>
          </select>
        </div>
        <div>
          <label>探活路径</label>
          <input v-model="form.health_path" placeholder="/healthz ，留空则探活站点根路径" />
        </div>
        <div>
          <label>转发超时（毫秒，0 用全局默认）</label>
          <input v-model.number="form.timeout_ms" type="number" min="0" max="300000" step="100" />
        </div>
        <div style="grid-column: 1 / -1;">
          <label>额外请求头 JSON（可选）</label>
          <input v-model="form.extra_headers_text" placeholder='{"X-Foo":"bar"}' />
        </div>
        <div style="grid-column: 1 / -1;">
          <label>熔断策略 JSON（可选，留空用全局默认）</label>
          <input v-model="form.breaker_text" placeholder='{"fail_rate":0.5,"min_requests":5,"open_seconds":30}' />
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
          <th>渠道</th>
          <th>Base URL</th>
          <th>探活</th>
          <th>状态</th>
          <th>健康</th>
          <th v-if="canWrite">操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="items.length === 0">
          <td :colspan="canWrite ? 6 : 5" class="muted">还没有渠道</td>
        </tr>
        <tr v-for="item in items" :key="item.id">
          <td>
            <span class="name-with-dot">
              <span class="dot" :class="item.health?.color || 'gray'" :title="healthTitle(item)"></span>
              {{ item.name }}
            </span>
          </td>
          <td class="mono">{{ item.base_url }}</td>
          <td class="mono muted">{{ item.health_path || '/' }}</td>
          <td><span class="badge" :class="statusClass(item.status)">{{ statusLabel(item.status) }}</span></td>
          <td>
            <span class="health-label">
              <span class="dot" :class="item.health?.color || 'gray'"></span>
              {{ healthText(item) }}
            </span>
          </td>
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

const items = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const canWrite = computed(() => hasCap('channel.write'))
const form = reactive(emptyForm())

function emptyForm() {
  return {
    id: null,
    name: '',
    base_url: '',
    credential: '',
    status: 'enabled',
    channel_type: 'openai_compat',
    extra_headers_text: '',
    health_path: '/healthz',
    timeout_ms: 0,
    breaker_text: '',
  }
}

function resetForm(src) {
  Object.assign(form, emptyForm(), src || {})
}

function healthText(item) {
  const h = item.health || {}
  if (item.status === 'disabled') return '已停用'
  if (item.status === 'offline') return '已下架'
  if (h.breaker === 'open') return '熔断中'
  if (h.breaker === 'half') return '半开'
  if (h.status === 'healthy') return '健康'
  if (h.status === 'unhealthy') return '不健康'
  return '未探活'
}

function healthTitle(item) {
  const h = item.health || {}
  const parts = [healthText(item)]
  if (h.last_probe_at) parts.push('最近 ' + h.last_probe_at)
  if (h.last_error) parts.push(h.last_error)
  return parts.join(' · ')
}

function statusLabel(status) {
  if (status === 'enabled') return '启用'
  if (status === 'offline') return '下架'
  return '停用'
}

function statusClass(status) {
  if (status === 'enabled') return 'on'
  if (status === 'offline') return 'warn'
  return 'off'
}

async function load() {
  error.value = ''
  const data = await api.listChannels()
  items.value = data.items || []
}

function startCreate() {
  notice.value = ''
  resetForm()
  editing.value = true
}

function startEdit(item) {
  notice.value = ''
  resetForm({
    id: item.id,
    name: item.name,
    base_url: item.base_url,
    credential: '',
    status: item.status,
    channel_type: item.channel_type || 'openai_compat',
    extra_headers_text: item.extra_headers && Object.keys(item.extra_headers).length
      ? JSON.stringify(item.extra_headers)
      : '',
    health_path: item.health_path || '',
    timeout_ms: item.timeout_ms || 0,
    breaker_text: item.breaker_policy ? JSON.stringify(item.breaker_policy) : '',
  })
  editing.value = true
}

function parseHeaders(text) {
  const t = (text || '').trim()
  if (!t) return {}
  const obj = JSON.parse(t)
  if (typeof obj !== 'object' || Array.isArray(obj) || obj == null) {
    throw new Error('额外请求头必须是 JSON 对象')
  }
  return obj
}

function parseBreaker(text) {
  const t = (text || '').trim()
  if (!t) return null
  const obj = JSON.parse(t)
  if (typeof obj !== 'object' || Array.isArray(obj) || obj == null) {
    throw new Error('熔断策略必须是 JSON 对象')
  }
  return obj
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const body = {
      name: form.name,
      base_url: form.base_url,
      credential: form.credential,
      status: form.status,
      channel_type: form.channel_type,
      extra_headers: parseHeaders(form.extra_headers_text),
      health_path: form.health_path,
      timeout_ms: Number(form.timeout_ms) || 0,
      breaker_policy: parseBreaker(form.breaker_text),
    }
    if (form.id) await api.updateChannel(form.id, body)
    else await api.createChannel(body)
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
  if (!confirm(`删除渠道「${item.name}」？`)) return
  error.value = ''
  notice.value = ''
  try {
    await api.deleteChannel(item.id)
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
