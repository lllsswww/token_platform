<template>
  <section class="card">
    <div class="toolbar">
      <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="refresh">刷新</button>
      <span class="muted" v-if="data">{{ data.instances?.length || 0 }} 个网关实例 · 快照 {{ data.snapshot || '—' }}</span>
      <router-link v-if="data?.firing" class="usage-link" to="/alerts">{{ data.firing }} 条告警</router-link>
    </div>
    <div v-if="error" class="alert err">{{ error }}</div>

    <div class="stat-grid health-grid">
      <article class="stat-card" :class="toneRate">
        <div class="stat-kicker">错误率</div>
        <div class="stat-value">
          <span class="mono">{{ pct(data?.error_rate) }}</span>
        </div>
        <div class="stat-sub">{{ data?.requests || 0 }} 次请求里的 ≥400</div>
      </article>
      <article class="stat-card" :class="toneP99">
        <div class="stat-kicker">P99</div>
        <div class="stat-value">
          <span class="mono">{{ data ? data.p99_ms : '—' }}</span>
          <span class="stat-den">ms</span>
        </div>
        <div class="stat-sub">各实例滚动窗口取最大</div>
      </article>
      <article class="stat-card">
        <div class="stat-kicker">QPS</div>
        <div class="stat-value"><span class="mono">{{ qpsLabel }}</span></div>
        <div class="stat-sub">当前分钟窗口合计</div>
      </article>
      <article class="stat-card" :class="toneLag">
        <div class="stat-kicker">Kafka 积压</div>
        <div class="stat-value"><span class="mono">{{ lagLabel }}</span></div>
        <div class="stat-sub">{{ data?.kafka_ok ? '计量消费组 lag' : (data?.kafka_error || '管道不可见') }}</div>
      </article>
      <article class="stat-card" :class="data?.recon_mismatch ? 'tone-danger' : ''">
        <div class="stat-kicker">对账</div>
        <div class="stat-value">
          <span class="mono">{{ data ? data.recon_mismatch : '—' }}</span>
          <span class="stat-den">mismatched</span>
        </div>
        <div class="stat-sub">差异只告警，不自动改账</div>
      </article>
      <article class="stat-card" :class="data?.open_breakers ? 'tone-danger' : ''">
        <div class="stat-kicker">熔断渠道</div>
        <div class="stat-value"><span class="mono">{{ data ? data.open_breakers : '—' }}</span></div>
        <div class="stat-sub">open 状态，不再被选路</div>
      </article>
      <article class="stat-card" :class="tone429">
        <div class="stat-kicker">429</div>
        <div class="stat-value"><span class="mono">{{ data ? data.status_429 : '—' }}</span></div>
        <div class="stat-sub">闸门拒绝 · Redis 失败 {{ data?.redis_fail || 0 }}</div>
      </article>
      <article class="stat-card" :class="toneGPU">
        <div class="stat-kicker">GPU</div>
        <div class="stat-value">
          <span class="mono">{{ gpuLabel }}</span>
        </div>
        <div class="stat-sub">{{ data?.gpu_used || 0 }} / {{ data?.gpu_capacity || 0 }} 卡在跑</div>
      </article>
    </div>

    <h2 class="section-label">依赖</h2>
    <div class="dep-row">
      <span class="dep-pill" :class="depClass(data?.mysql_ok)">MySQL {{ data?.mysql_ok ? '正常' : '失败' }}</span>
      <span class="dep-pill" :class="depClass(data?.redis_ok)">Redis {{ data?.redis_ok ? '正常' : '失败' }} · {{ data?.fail_policy || 'allow' }}</span>
      <span class="dep-pill" :class="kafkaClass">Kafka {{ data?.kafka_ok ? '正常' : '失败' }}</span>
    </div>
    <p class="muted tiny">观测挂了不影响转发。限流 Redis 故障按配置放行或拒绝，默认 allow。</p>
  </section>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api } from '../api'

const data = ref(null)
const error = ref('')
const loading = ref(false)
let timer = null

const qpsLabel = computed(() => {
  if (!data.value) return '—'
  return Number(data.value.qps || 0).toFixed(1)
})
const lagLabel = computed(() => {
  if (!data.value) return '—'
  if (!data.value.kafka_ok) return '未知'
  return data.value.lag ?? 0
})
const gpuLabel = computed(() => {
  if (!data.value || !data.value.gpu_capacity) return '—'
  return `${Math.round((data.value.gpu_util || 0) * 100)}%`
})
const toneRate = computed(() => tone((data.value?.error_rate || 0) * 100, 1, 5))
const toneP99 = computed(() => {
  const n = data.value?.p99_ms || 0
  if (n >= 2000) return 'tone-danger'
  if (n >= 800) return 'tone-warn'
  return ''
})
const toneLag = computed(() => {
  if (!data.value?.kafka_ok) return 'tone-warn'
  if ((data.value.lag || 0) >= 200) return 'tone-warn'
  return ''
})
const tone429 = computed(() => ((data.value?.status_429 || 0) > 0 ? 'tone-warn' : ''))
const toneGPU = computed(() => {
  const u = data.value?.gpu_util || 0
  if (u >= 0.9) return 'tone-danger'
  if (u >= 0.8) return 'tone-warn'
  return ''
})
const kafkaClass = computed(() => depClass(!!data.value?.kafka_ok))

function tone(val, yellow, red) {
  if (val >= red) return 'tone-danger'
  if (val >= yellow) return 'tone-warn'
  return ''
}
function pct(n) {
  if (n == null) return '—'
  return `${(Number(n) * 100).toFixed(2)}%`
}
function depClass(ok) {
  if (ok === true) return ''
  if (ok === false) return 'tone-danger'
  return 'tone-warn'
}

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    data.value = await api.health()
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
