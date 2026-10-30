<template>
  <section class="card">
    <p class="lead tight">
      网关只负责投递。停掉计量服务后转发仍然成功，这里的积压会变大。金额不会出现在这条管道里。
    </p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="data && !data.kafka_ok" class="alert err">
      Kafka 连不上{{ data.kafka_error ? '：' + data.kafka_error : '' }}。网关仍可转发，用量会在恢复后补上（队列满时可能丢）。
    </div>

    <div class="toolbar">
      <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="refresh">刷新</button>
      <span class="muted" v-if="data">topic {{ data.topic || 'usage-event' }} · group {{ data.group || 'metering' }}</span>
    </div>

    <div class="stat-grid pipeline-stats">
      <article class="stat-card" :class="lagTone">
        <div class="stat-kicker">积压</div>
        <div class="stat-value">
          <span class="mono">{{ lagLabel }}</span>
          <span class="stat-den">条</span>
        </div>
        <div class="stat-sub">{{ lagHint }}</div>
      </article>
      <article class="stat-card">
        <div class="stat-kicker">最近消费</div>
        <div class="stat-value">
          <span class="mono">{{ lastConsumeLabel }}</span>
        </div>
        <div class="stat-sub">{{ data?.last_consume_at ? formatTime(data.last_consume_at) : '还没有成功消费' }}</div>
      </article>
      <article class="stat-card" :class="data?.dead_letter ? 'tone-warn' : ''">
        <div class="stat-kicker">死信</div>
        <div class="stat-value">
          <span class="mono">{{ data ? data.dead_letter : '—' }}</span>
          <span class="stat-den">条未重放</span>
        </div>
        <div class="stat-sub">校验失败或多次重试仍写不进库</div>
      </article>
    </div>

    <h2 class="section-label">最近消费</h2>
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>时间</th>
            <th>request_id</th>
            <th>模型</th>
            <th class="num">tokens</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="recent.length === 0">
            <td colspan="4" class="muted">消费者还没写下最近记录。确认计量进程已启动，并打一笔成功的试调用。</td>
          </tr>
          <tr v-for="(item, idx) in recent" :key="item.request_id + idx">
            <td>{{ formatRelative(item.consumed_at) }}</td>
            <td>
              <router-link class="usage-link" :to="{ path: '/account-center', query: { section: 'usage', request_id: item.request_id } }">
                <span class="mono">{{ item.request_id }}</span>
              </router-link>
            </td>
            <td class="mono">{{ item.model || '—' }}</td>
            <td class="num mono">{{ item.total_tokens ?? '—' }}</td>
          </tr>
        </tbody>
      </table>
    </div>

    <h2 class="section-label">死信</h2>
    <p class="lead tight">按 request_id 重新投递到用量 topic。已落库的不会重复计数。</p>
    <div v-if="replayNotice" class="alert ok">{{ replayNotice }}</div>
    <div v-if="replayError" class="alert err">{{ replayError }}</div>
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>时间</th>
            <th>request_id</th>
            <th>原因</th>
            <th>重试</th>
            <th v-if="canReplay">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="deadLetters.length === 0">
            <td :colspan="canReplay ? 5 : 4" class="muted">没有未处理的死信。</td>
          </tr>
          <tr v-for="item in deadLetters" :key="item.id">
            <td>
              <div>{{ formatTime(item.created_at) }}</div>
              <div class="muted tiny">{{ formatRelative(item.created_at) }}</div>
            </td>
            <td class="mono">{{ item.request_id || '—' }}</td>
            <td>{{ item.error_message }}</td>
            <td class="mono">{{ item.retry_count }}</td>
            <td v-if="canReplay">
              <Can cap="metering.replay">
                <button
                  class="btn secondary btn-sm"
                  type="button"
                  :disabled="!item.request_id || replaying === item.request_id"
                  @click="replay(item.request_id)"
                >{{ replaying === item.request_id ? '投递中…' : '重放' }}</button>
              </Can>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'

const data = ref(null)
const deadLetters = ref([])
const error = ref('')
const loading = ref(false)
const replaying = ref('')
const replayNotice = ref('')
const replayError = ref('')
let timer = null

const canReplay = computed(() => hasCap('metering.replay'))
const recent = computed(() => data.value?.recent || [])
const lagLabel = computed(() => {
  if (!data.value) return '—'
  if (!data.value.kafka_ok) return '未知'
  return data.value.lag ?? 0
})
const lagHint = computed(() => {
  if (!data.value?.kafka_ok) return '看不到位移时无法计算积压'
  if (!data.value.lag) return '消费者跟上了投递'
  return '未提交的消息还在 topic 里'
})
const lagTone = computed(() => {
  if (!data.value?.kafka_ok) return 'tone-warn'
  if ((data.value.lag || 0) > 20) return 'tone-warn'
  return ''
})
const lastConsumeLabel = computed(() => {
  const raw = data.value?.last_consume_at
  if (!raw) return '—'
  return formatRelative(raw)
})

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const [pipe, dlt] = await Promise.all([
      api.meteringPipeline(),
      api.listDeadLetters('open=1&page_size=20'),
    ])
    data.value = pipe
    deadLetters.value = dlt.items || []
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

async function replay(id) {
  replayNotice.value = ''
  replayError.value = ''
  replaying.value = id
  try {
    await api.replayDeadLetter(id)
    replayNotice.value = `已重新投递 ${id}。若明细已存在，不会重复落库。`
    await refresh()
  } catch (e) {
    replayError.value = e.message
  } finally {
    replaying.value = ''
  }
}

function formatTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function formatRelative(iso) {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const diff = Date.now() - d.getTime()
  const sec = Math.round(diff / 1000)
  if (sec < 10) return '刚刚'
  if (sec < 60) return `${sec} 秒前`
  const min = Math.round(sec / 60)
  if (min < 60) return `${min} 分钟前`
  const hr = Math.round(min / 60)
  if (hr < 24) return `${hr} 小时前`
  return `${Math.round(hr / 24)} 天前`
}

onMounted(async () => {
  await refresh()
  timer = setInterval(refresh, 8000)
})
onUnmounted(() => {
  if (timer) clearInterval(timer)
})
</script>
