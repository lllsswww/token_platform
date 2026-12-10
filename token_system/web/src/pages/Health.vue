<template>
  <section class="card">
    <div class="toolbar health-toolbar">
      <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="refresh">刷新</button>
      <span class="muted" v-if="data">{{ instanceLabel }}</span>
      <div v-if="data" class="dep-row">
        <span class="dep-pill" :class="depClass(data.mysql_ok)">MySQL {{ data.mysql_ok ? '正常' : '失败' }}</span>
        <span class="dep-pill" :class="depClass(data.redis_ok)">Redis {{ data.redis_ok ? '正常' : '失败' }} · {{ data.fail_policy || 'allow' }}</span>
        <span class="dep-pill" :class="kafkaClass">Kafka {{ data.kafka_ok ? '正常' : '失败' }}</span>
      </div>
      <router-link v-if="data?.firing" class="usage-link" to="/alerts">{{ data.firing }} 条告警</router-link>
      <button
        v-if="data?.snapshot"
        class="btn secondary btn-sm"
        type="button"
        :title="data.snapshot"
        @click="copySnapshot"
      >{{ snapshotNote || '复制快照' }}</button>
    </div>
    <p v-if="data" class="muted tiny health-note">观测挂了不影响转发。限流 Redis 故障按配置放行或拒绝，默认 allow。</p>
    <div v-if="error" class="alert err">{{ error }}</div>

    <h2 class="section-label">调用</h2>
    <div class="stat-grid health-grid">
      <article class="stat-card" :class="rateClass">
        <div class="stat-kicker">错误率</div>
        <div class="stat-value">
          <span class="mono">{{ rateLabel }}</span>
        </div>
        <div class="stat-sub">{{ rateHint }}</div>
      </article>
      <article class="stat-card" :class="data && !trafficKnown ? 'tone-warn' : ''">
        <div class="stat-kicker">QPS</div>
        <div class="stat-value"><span class="mono">{{ qpsLabel }}</span></div>
        <div class="stat-sub">当前分钟窗口合计</div>
      </article>
      <article class="stat-card" :class="toneP99">
        <div class="stat-kicker">慢请求耗时</div>
        <div class="stat-value">
          <span class="mono">{{ p99Label }}</span>
          <span v-if="p99Measured" class="stat-den">毫秒</span>
        </div>
        <div class="stat-sub">{{ p99Hint }}</div>
      </article>
      <article class="stat-card" :class="limitClass">
        <div class="stat-kicker">限流次数</div>
        <div class="stat-value">
          <span class="mono">{{ limitLabel }}</span>
          <span v-if="windowKnown" class="stat-den">次</span>
        </div>
        <div class="stat-sub">{{ limitHint }}</div>
      </article>
    </div>

    <h2 class="section-label">账与资源</h2>
    <div class="stat-grid health-grid">
      <article class="stat-card" :class="toneLag">
        <div class="stat-kicker">Kafka 积压</div>
        <div class="stat-value"><span class="mono">{{ lagLabel }}</span></div>
        <div class="stat-sub">{{ data?.kafka_ok ? '计量消费组 lag' : (data?.kafka_error || '管道不可见') }}</div>
      </article>
      <article class="stat-card" :class="reconClass">
        <div class="stat-kicker">对账</div>
        <div class="stat-value">
          <span class="mono">{{ reconLabel }}</span>
          <span v-if="data?.recon_ok" class="stat-den">笔</span>
        </div>
        <div class="stat-sub">差异只告警，不自动改账</div>
      </article>
      <article class="stat-card" :class="breakerClass">
        <div class="stat-kicker">熔断渠道</div>
        <div class="stat-value"><span class="mono">{{ breakerLabel }}</span></div>
        <div class="stat-sub">open 状态，不再被选路</div>
      </article>
      <article class="stat-card" :class="toneGPU">
        <div class="stat-kicker">GPU</div>
        <div class="stat-value">
          <span class="mono">{{ gpuLabel }}</span>
          <span v-if="gpuUnit" class="stat-den">{{ gpuUnit }}</span>
        </div>
        <div class="stat-sub">{{ gpuHint }}</div>
      </article>
    </div>

    <h2 class="section-label">网关实例</h2>
    <p v-if="data && data.metrics_ok === false" class="muted">网关指标取不到。</p>
    <p v-else-if="data && !instances.length" class="muted">没有上报的网关实例。</p>
    <div v-else-if="instances.length" class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>实例</th>
            <th>近 5 分钟请求</th>
            <th>错误</th>
            <th>限流次数</th>
            <th>Redis 失败</th>
            <th>慢请求耗时</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="inst in instances" :key="inst.instance">
            <td class="mono">{{ inst.instance || '—' }}</td>
            <td class="mono">{{ windowCell(inst, inst.window_requests) }}</td>
            <td class="mono">{{ windowCell(inst, inst.window_errors) }}</td>
            <td class="mono">{{ windowCell(inst, inst.window_429) }}</td>
            <td class="mono">{{ windowCell(inst, inst.window_redis_fail) }}</td>
            <td class="mono">{{ p99Cell(inst) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { failWhen, usePolling } from '../composables/usePolling'
import { copyText } from '../composables/useToast'

const data = ref(null)
const error = ref('')
const loading = ref(false)
const snapshotNote = ref('')

const instances = computed(() => data.value?.instances || [])
const trafficKnown = computed(() => data.value?.metrics_ok === true && instances.value.length > 0)
const windowKnown = computed(() => data.value?.window_ok === true)
const instanceLabel = computed(() => {
  if (!data.value) return ''
  if (data.value.metrics_ok === false) return '网关指标不可用'
  return `${instances.value.length} 个网关实例`
})
const rateLabel = computed(() => {
  if (!data.value) return '—'
  if (!windowKnown.value) return '无数据'
  if (data.value.window_idle) return '无请求'
  return pct(data.value.error_rate)
})
const rateHint = computed(() => {
  if (!data.value) return '近 5 分钟'
  if (data.value.metrics_ok === false) return '网关指标取不到'
  if (!instances.value.length) return '没有上报的网关实例'
  if (!windowKnown.value) return '近 5 分钟口径未齐'
  if (data.value.window_idle) return '近 5 分钟'
  return `近 5 分钟 ${data.value.requests || 0} 次里的 ≥400`
})
const rateClass = computed(() => {
  if (!data.value) return ''
  if (!windowKnown.value) return 'tone-warn'
  if (data.value.window_idle) return ''
  return tone((data.value.error_rate || 0) * 100, 1, 5)
})
const limitLabel = computed(() => {
  if (!data.value) return '—'
  if (!windowKnown.value) return '无数据'
  return data.value.status_429 ?? 0
})
const limitHint = computed(() => {
  if (!windowKnown.value) return '近 5 分钟'
  return `近 5 分钟，Redis 失败 ${data.value?.redis_fail || 0}`
})
const qpsLabel = computed(() => {
  if (!data.value) return '—'
  if (!trafficKnown.value) return '无数据'
  return Number(data.value.qps || 0).toFixed(1)
})
const p99Measured = computed(() => {
  if (!trafficKnown.value) return false
  if ((data.value?.p99_ms || 0) > 0) return true
  return !data.value?.window_idle && (data.value?.requests || 0) > 0
})
const p99Label = computed(() => {
  if (!data.value) return '—'
  if (!trafficKnown.value) return '无数据'
  if (!p99Measured.value) return '—'
  return data.value.p99_ms ?? 0
})
const p99Hint = computed(() => {
  if (!data.value) return '取最慢一台网关的近期耗时'
  if (data.value.metrics_ok === false) return '网关指标取不到'
  if (!instances.value.length) return '没有上报的网关实例'
  if (!p99Measured.value) return '没有样本'
  return '取最慢一台网关的近期耗时'
})
const lagLabel = computed(() => {
  if (!data.value) return '—'
  if (!data.value.kafka_ok) return '未知'
  return data.value.lag ?? 0
})
const limitClass = computed(() => {
  if (!data.value) return ''
  if (!windowKnown.value) return 'tone-warn'
  return (data.value.status_429 || 0) > 0 ? 'tone-warn' : ''
})
const toneP99 = computed(() => {
  if (!trafficKnown.value) return data.value ? 'tone-warn' : ''
  const n = data.value?.p99_ms || 0
  if (!p99Measured.value) return ''
  if (n >= 2000) return 'tone-danger'
  if (n >= 800) return 'tone-warn'
  return ''
})
const toneLag = computed(() => {
  if (!data.value?.kafka_ok) return 'tone-warn'
  if ((data.value.lag || 0) >= 200) return 'tone-warn'
  return ''
})
const reconLabel = computed(() => {
  if (!data.value) return '—'
  if (data.value.recon_ok === false) return '无数据'
  return data.value.recon_mismatch ?? 0
})
const reconClass = computed(() => {
  if (!data.value) return ''
  if (data.value.recon_ok === false) return 'tone-warn'
  return data.value.recon_mismatch ? 'tone-danger' : ''
})
const breakerLabel = computed(() => {
  if (!data.value) return '—'
  if (data.value.breakers_ok === false) return '无数据'
  return data.value.open_breakers ?? 0
})
const breakerClass = computed(() => {
  if (!data.value) return ''
  if (data.value.breakers_ok === false) return 'tone-warn'
  return data.value.open_breakers ? 'tone-danger' : ''
})
const toneGPU = computed(() => {
  if (data.value && data.value.gpu_ok === false) return 'tone-warn'
  const u = data.value?.gpu_util || 0
  if (u >= 0.9) return 'tone-danger'
  if (u >= 0.8) return 'tone-warn'
  return ''
})
const gpuLabel = computed(() => {
  if (!data.value) return '—'
  if (data.value.gpu_ok === false) return '无数据'
  if (!data.value.gpu_capacity) return `${data.value.gpu_used || 0} / 0`
  return `${Math.round((data.value.gpu_util || 0) * 100)}%`
})
const gpuUnit = computed(() => (data.value?.gpu_ok && !data.value?.gpu_capacity ? '卡' : ''))
const gpuHint = computed(() => {
  if (!data.value) return ''
  if (data.value.gpu_ok === false) return '占用查不到'
  if (!data.value.gpu_capacity) return '没有活跃计算池'
  return `${data.value.gpu_used || 0} / ${data.value.gpu_capacity || 0} 卡在跑`
})

function windowCell(inst, n) {
  if (!inst?.rate_window_sec) return '无数据'
  return n || 0
}
function p99Cell(inst) {
  const ms = inst?.p99_ms || 0
  if (ms > 0) return `${ms} 毫秒`
  if ((inst?.window_requests || 0) > 0) return '0 毫秒'
  return '—'
}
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

async function copySnapshot() {
  const text = data.value?.snapshot || ''
  if (!text) return
  snapshotNote.value = (await copyText(text)) ? '已复制' : '未能复制'
  setTimeout(() => { snapshotNote.value = '' }, 1500)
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

onMounted(refresh)
usePolling(failWhen(refresh, () => !!error.value), { interval: 8000 })
</script>
