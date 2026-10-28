<template>
  <section class="card">
    <div class="toolbar">
      <button
        v-for="tab in tabs"
        :key="tab.id"
        class="btn secondary btn-sm"
        type="button"
        :class="{ on: category === tab.id }"
        @click="setCategory(tab.id)"
      >{{ tab.label }}</button>
    </div>
    <div class="toolbar">
      <label v-if="portal">
        状态
        <select v-model="unread" @change="refresh">
          <option value="">全部</option>
          <option value="1">未读</option>
          <option value="0">已读</option>
        </select>
      </label>
      <label>
        关键词
        <input v-model="q" type="search" placeholder="标题或摘要" @keydown.enter="refresh" />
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
      <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="refresh">刷新</button>
      <button v-if="portal" class="btn secondary btn-sm" type="button" :disabled="loading || unreadCount === 0" @click="readAll">全部已读</button>
      <span class="muted">{{ portal ? unreadCount + ' 未读' : items.length + ' 条' }}</span>
    </div>
    <div v-if="!portal" class="muted tiny" style="margin-bottom:12px;">平台会话查看各租户的通知事件，不在这里标已读。发送结果在投递日志。</div>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div v-if="!loading && !items.length" class="empty-board" style="padding:36px 8px;">
      <p class="lead">没有通知。</p>
    </div>
    <ul class="alert-list">
      <li v-for="item in items" :key="item.tenant_id + '-' + item.id" :class="item.level === 'high' ? 'tone-danger' : ''">
        <div class="alert-head">
          <span v-if="portal && !item.read_at" class="badge warn">未读</span>
          <span v-else-if="portal" class="badge off">已读</span>
          <span class="badge" :class="item.level === 'high' ? 'danger-badge' : 'off'">{{ item.level === 'high' ? '高' : '普通' }}</span>
          <strong>{{ item.title }}</strong>
          <span class="muted tiny">{{ item.type_label || item.type }}</span>
        </div>
        <p>{{ item.summary }}</p>
        <div class="muted tiny">
          <span v-if="!portal">租户 {{ item.tenant_id }} · </span>
          {{ formatTime(item.created_at) }}
          <button class="btn secondary btn-sm" type="button" @click="openId = openId === item.id ? 0 : item.id">{{ openId === item.id ? '收起' : '详情' }}</button>
          <button v-if="portal && !item.read_at" class="btn secondary btn-sm" type="button" @click="mark(item)">标为已读</button>
          <template v-if="portal && item.type === 'member.invite' && item.invite_id && !item.read_at">
            <button class="btn secondary btn-sm" type="button" :disabled="saving" @click="answer(item, true)">是</button>
            <button class="btn secondary btn-sm" type="button" :disabled="saving" @click="answer(item, false)">否</button>
          </template>
          <router-link v-if="portal && item.action" class="btn secondary btn-sm" :to="item.action.path">{{ item.action.label }}</router-link>
        </div>
        <div v-if="openId === item.id" class="muted tiny" style="margin-top:8px;">
          <p v-for="line in item.detail || []" :key="line">{{ line }}</p>
          <pre v-if="!portal && item.payload" class="mono tiny">{{ pretty(item.payload) }}</pre>
        </div>
      </li>
    </ul>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { applyIdentity, session } from '../auth'

const tabs = [
  { id: '', label: '全部' },
  { id: 'quota', label: '配额' },
  { id: 'billing', label: '资金' },
  { id: 'provisioning', label: '开通' },
  { id: 'account', label: '账号' },
]

const items = ref([])
const unreadCount = ref(0)
const error = ref('')
const notice = ref('')
const loading = ref(false)
const tenantId = ref('')
const category = ref('')
const unread = ref('')
const q = ref('')
const fromLocal = ref('')
const toLocal = ref('')
const openId = ref(0)
const saving = ref(false)
const router = useRouter()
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

function pretty(payload) {
  try {
    return JSON.stringify(payload, null, 2)
  } catch {
    return String(payload)
  }
}

function publishUnread(n) {
  window.dispatchEvent(new CustomEvent('cp:unread', { detail: n }))
}

function setCategory(id) {
  category.value = id
  refresh()
}

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const params = new URLSearchParams()
    if (category.value) params.set('category', category.value)
    if (portal.value && unread.value) params.set('unread', unread.value)
    if (q.value.trim()) params.set('q', q.value.trim())
    const from = toRFC3339(fromLocal.value)
    const to = toRFC3339(toLocal.value)
    if (from) params.set('from', from)
    if (to) params.set('to', to)
    if (!portal.value && tenantId.value) params.set('tenant_id', tenantId.value)
    const data = await api.listNotifications(params.toString())
    items.value = data.items || []
    unreadCount.value = data.unread || 0
    if (portal.value) publishUnread(unreadCount.value)
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

function inviteExplain(e) {
  if (e.code === 'BINDING_HELD') return '这个账号还绑定在其他企业。先解除原绑定，再接受邀请。'
  if (e.code === 'INVITE_REVOKED') return '邀请已撤销。'
  if (e.code === 'INVITE_DECLINED') return '邀请已拒绝。'
  if (e.code === 'INVITE_USED') return '邀请已经接受。'
  if (e.code === 'INVITE_EXPIRED') return '邀请已过期。'
  return e.message
}

async function answer(item, yes) {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    if (yes) {
      const data = await api.acceptInvite({ id: item.invite_id })
      if (data.capabilities) applyIdentity(data)
      else applyIdentity(await api.me())
      router.replace('/home')
      return
    }
    await api.declineInvite({ id: item.invite_id })
    notice.value = '已拒绝'
    await refresh()
  } catch (e) {
    const msg = inviteExplain(e)
    await refresh()
    error.value = msg
  } finally {
    saving.value = false
  }
}

async function mark(item) {
  error.value = ''
  try {
    await api.readNotification(item.id)
    await refresh()
  } catch (e) {
    error.value = e.message
  }
}

async function readAll() {
  error.value = ''
  try {
    await api.readAllNotifications()
    await refresh()
  } catch (e) {
    error.value = e.message
  }
}

onMounted(refresh)
</script>
