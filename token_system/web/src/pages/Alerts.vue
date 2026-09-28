<template>
  <section class="card">
    <p class="lead tight">运维当前 firing。配额、对账、积压、熔断走这里。客户站内信在通知，不嵌在本页。</p>
    <div class="toolbar">
      <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="refresh">刷新</button>
      <span class="muted">{{ items.length }} 条</span>
    </div>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="!loading && items.length === 0" class="empty-board" style="padding:36px 8px;">
      <p class="lead">没有 firing 告警。</p>
    </div>
    <ul class="alert-list">
      <li v-for="a in items" :key="a.id" :class="a.severity === 'red' ? 'tone-danger' : 'tone-warn'">
        <div class="alert-head">
          <span class="badge" :class="a.severity === 'red' ? 'danger-badge' : 'warn'">{{ a.severity === 'red' ? '红' : '黄' }}</span>
          <strong>{{ a.title }}</strong>
          <span class="muted tiny mono">{{ a.id }}</span>
        </div>
        <p>{{ a.detail }}</p>
        <div class="muted tiny">{{ a.source || 'controlplane' }} · 自 {{ formatTime(a.since) }}</div>
      </li>
    </ul>
  </section>
</template>

<script setup>
import { onMounted, onUnmounted, ref } from 'vue'
import { api } from '../api'

const items = ref([])
const error = ref('')
const loading = ref(false)
let timer = null

function formatTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listAlerts()
    items.value = data.items || []
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

onMounted(async () => {
  await refresh()
  timer = setInterval(refresh, 8000)
})
onUnmounted(() => {
  if (timer) clearInterval(timer)
})
</script>
