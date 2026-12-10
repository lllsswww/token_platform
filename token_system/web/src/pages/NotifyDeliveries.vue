<template>
  <section class="card">
    <div class="toolbar">
      <label>
        状态
        <select v-model="status" @change="reload">
          <option value="">全部</option>
          <option value="pending">待发送</option>
          <option value="sending">发送中</option>
          <option value="sent">已发送</option>
          <option value="failed">失败待重试</option>
          <option value="dead">死信</option>
        </select>
      </label>
      <label>
        渠道
        <select v-model="channel" @change="reload">
          <option value="">全部</option>
          <option value="email">邮件</option>
          <option value="feishu">飞书</option>
        </select>
      </label>
      <label>
        事件
        <select v-model="eventType" @change="reload">
          <option value="">全部</option>
          <option v-for="opt in eventOptions" :key="opt.value" :value="opt.value">{{ opt.label }}</option>
        </select>
      </label>
      <label>
        从
        <input v-model="fromLocal" type="datetime-local" />
      </label>
      <label>
        到
        <input v-model="toLocal" type="datetime-local" />
      </label>
      <label v-if="!portal">
        租户
        <input v-model="tenantId" type="number" min="1" placeholder="全部" />
      </label>
      <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="reload">刷新</button>
      <span class="muted">{{ items.length }} 条</span>
      <button class="btn secondary btn-sm" type="button" :disabled="loading || !stack.length" @click="prev">上一页</button>
      <button class="btn secondary btn-sm" type="button" :disabled="loading || !hasMore" @click="next">下一页</button>
    </div>
    <div v-if="error" class="alert err">{{ error }}</div>
    <table class="data">
      <thead>
        <tr><th>时间</th><th v-if="!portal">租户</th><th>事件</th><th>渠道</th><th>状态</th><th>次数</th><th>错误</th></tr>
      </thead>
      <tbody>
        <tr v-for="row in items" :key="row.id">
          <td class="muted tiny">{{ formatTime(row.created_at) }}</td>
          <td v-if="!portal" class="mono">{{ row.tenant_id }}</td>
          <td>{{ row.type_label || row.type }}</td>
          <td>{{ row.channel_label || row.channel }}</td>
          <td><span class="badge" :class="badge(row.status)">{{ row.status_label || row.status }}</span></td>
          <td class="mono">{{ row.attempt }}</td>
          <td class="muted tiny">{{ row.last_error || '—' }}</td>
        </tr>
        <tr v-if="!loading && !items.length"><td :colspan="portal ? 6 : 7" class="muted">没有投递记录</td></tr>
      </tbody>
    </table>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { session } from '../auth'

const eventOptions = [
  { value: 'quota.threshold', label: '配额阈值' },
  { value: 'billing.grace', label: '进入宽限期' },
  { value: 'billing.suspended', label: '欠费停用' },
  { value: 'bill.issued', label: '账单已生成' },
  { value: 'billing.restored', label: '欠费已恢复' },
  { value: 'recharge.confirmed', label: '充值已到账' },
  { value: 'provisioning.failed', label: '开通失败' },
  { value: 'provisioning.force_released', label: '平台已释放资源' },
  { value: 'kyc.decided', label: '认证审核结果' },
]

const items = ref([])
const error = ref('')
const loading = ref(false)
const status = ref('')
const channel = ref('')
const eventType = ref('')
const fromLocal = ref('')
const toLocal = ref('')
const tenantId = ref('')
const beforeId = ref(0)
const stack = ref([])
const hasMore = ref(false)
const portal = computed(() => session.data_scope?.type === 'tenant')

function formatTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function toRFC3339(local) {
  if (!local) return ''
  const d = new Date(local)
  if (Number.isNaN(d.getTime())) return ''
  return d.toISOString()
}

function badge(s) {
  if (s === 'sent') return 'on'
  if (s === 'dead' || s === 'failed') return 'danger-badge'
  if (s === 'pending' || s === 'sending') return 'warn'
  return 'off'
}

function resetPage() {
  beforeId.value = 0
  stack.value = []
}

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const q = new URLSearchParams()
    if (status.value) q.set('status', status.value)
    if (channel.value) q.set('channel', channel.value)
    if (eventType.value) q.set('type', eventType.value)
    const from = toRFC3339(fromLocal.value)
    const to = toRFC3339(toLocal.value)
    if (from) q.set('from', from)
    if (to) q.set('to', to)
    if (!portal.value && tenantId.value) q.set('tenant_id', tenantId.value)
    if (beforeId.value) q.set('before_id', String(beforeId.value))
    const data = await api.listNotificationDeliveries(q.toString())
    items.value = data.items || []
    hasMore.value = !!data.has_more
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

function reload() {
  resetPage()
  refresh()
}

function next() {
  if (!hasMore.value || !items.value.length) return
  stack.value = [...stack.value, beforeId.value]
  beforeId.value = items.value[items.value.length - 1].id
  refresh()
}

function prev() {
  if (!stack.value.length) return
  const copy = stack.value.slice()
  beforeId.value = copy.pop() || 0
  stack.value = copy
  refresh()
}

onMounted(refresh)
</script>
