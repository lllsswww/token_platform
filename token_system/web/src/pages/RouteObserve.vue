<template>
  <section class="card">
    <p class="lead tight">
      策略：<strong>{{ selectorLabel }}</strong>。
      这里只看探活与熔断，不检索历史请求。
    </p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="data && !data.redis" class="alert err">Redis 未连接，控制面看不到网关写入的探活结果。网关若也没有 Redis，各实例健康集不会一致。</div>

    <div class="toolbar">
      <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="refresh">刷新</button>
      <span class="muted" v-if="data">熔断中 {{ data.open_breakers || 0 }} · 不健康 {{ data.unhealthy || 0 }}</span>
    </div>

    <table>
      <thead>
        <tr>
          <th>渠道</th>
          <th>探活</th>
          <th>最近探活</th>
          <th>耗时</th>
          <th>熔断</th>
          <th>对外模型</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="!rows.length">
          <td colspan="6" class="muted">还没有渠道</td>
        </tr>
        <tr v-for="item in rows" :key="item.channel_id">
          <td>
            <span class="name-with-dot">
              <span class="dot" :class="item.health?.color || 'gray'"></span>
              {{ item.channel_name }}
            </span>
            <div class="muted mono">{{ item.base_url }}</div>
          </td>
          <td>
            <div>{{ statusText(item) }}</div>
            <div class="muted mono">{{ item.health?.probe_url || item.health_path || '/' }}</div>
            <div v-if="item.health?.last_error" class="muted">{{ item.health.last_error }}</div>
          </td>
          <td class="mono">{{ item.health?.last_probe_at || '—' }}</td>
          <td class="mono">{{ item.health?.last_latency_ms != null && item.health.last_probe_at ? item.health.last_latency_ms + ' ms' : '—' }}</td>
          <td>
            <span class="badge" :class="breakerClass(item.health?.breaker)">{{ breakerText(item.health?.breaker) }}</span>
            <div v-if="item.health?.breaker === 'open' && item.health?.breaker_until" class="muted">至 {{ item.health.breaker_until }}</div>
          </td>
          <td>
            <span v-if="!(item.models || []).length" class="muted">未映射</span>
            <span v-else class="mono">{{ (item.models || []).join(', ') }}</span>
          </td>
        </tr>
      </tbody>
    </table>
  </section>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api } from '../api'

const data = ref(null)
const error = ref('')
const loading = ref(false)
let timer = null

const rows = computed(() => data.value?.items || [])
const selectorLabel = computed(() => {
  const s = data.value?.route_selector
  if (s === 'weighted_rr') return '加权轮询'
  return s || '加权轮询'
})

function statusText(item) {
  const h = item.health || {}
  if (item.status === 'disabled') return '已停用'
  if (h.breaker === 'open') return '熔断跳过'
  if (h.status === 'healthy') return '健康'
  if (h.status === 'unhealthy') return '探活失败'
  return '尚未探活'
}

function breakerText(state) {
  if (state === 'open') return '熔断'
  if (state === 'half') return '半开'
  return '关闭'
}

function breakerClass(state) {
  if (state === 'open') return 'off danger-badge'
  if (state === 'half') return 'warn'
  return 'on'
}

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    data.value = await api.observeRouting()
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

onMounted(async () => {
  await refresh()
  timer = setInterval(refresh, 5000)
})
onUnmounted(() => {
  if (timer) clearInterval(timer)
})
</script>
