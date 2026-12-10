<template>
  <section class="card">
    <form class="toolbar" @submit.prevent="lookup">
      <label class="grow" style="margin:0;">
        Request ID
        <input v-model="requestId" class="mono" placeholder="例如 7c9e… 或客户端传入的 X-Request-Id" autocomplete="off" />
      </label>
      <button class="btn" type="submit" :disabled="loading || !requestId.trim()">排查</button>
    </form>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="!data && !error" class="empty-board" style="padding:32px 8px;">
      <p class="lead">还没有查。试调用成功后会显示 request_id，点「在时间线中查看」会跳到这里。</p>
    </div>

    <div v-if="data">
      <div class="meta" style="margin-bottom:16px;">
        <span>request_id <span class="mono">{{ data.request_id }}</span></span>
        <router-link v-if="canUsage" class="usage-link" :to="{ path: '/account-center', query: { section: 'usage', request_id: data.request_id } }">用量</router-link>
        <router-link v-if="canLedger" class="usage-link" :to="{ path: '/ledger', query: { request_id: data.request_id } }">流水</router-link>
      </div>

      <h2 class="section-label">闸门时间线</h2>
      <ol class="trace-line">
        <li v-if="!spans.length" class="muted">这条请求没有留下闸门跨度（可能发生在观测接入前，或 Redis 当时不可用）。下面仍可能有用量。</li>
        <li v-for="(sp, i) in spans" :key="i">
          <span class="trace-dot" :class="sp.status === 'error' ? 'off' : 'on'"></span>
          <div>
            <strong>{{ gateLabel(sp.name) }}</strong>
            <span class="muted tiny"> {{ sp.duration_ms }} ms</span>
            <div v-if="sp.name === 'route_attempt'" class="muted tiny">
              第 {{ sp.attrs?.attempt ?? 0 }} 次 · 渠道 {{ sp.attrs?.channel_id || '—' }} · 优先级 {{ sp.attrs?.priority ?? 0 }} · 状态 {{ sp.attrs?.status ?? 0 }} · {{ sp.attrs?.result || '—' }}
              <template v-if="sp.attrs?.cache_bypass"> · 缓存 {{ sp.attrs.cache_bypass }}</template>
            </div>
            <div class="muted tiny">{{ formatTime(sp.at) }}</div>
          </div>
        </li>
      </ol>

      <h2 class="section-label">调用步骤</h2>
      <ol class="trace-line">
        <li v-if="!steps.length" class="muted">这条请求没有 AI 步骤。知识库问答和智能体会把检索、模型和工具记在这里，24 小时内可回看。</li>
        <li v-for="(st, i) in steps" :key="'step-' + i">
          <span class="trace-dot" :class="stepOff(st) ? 'off' : 'on'"></span>
          <div>
            <strong>{{ stepLabel(st.type) }}</strong>
            <span class="muted tiny" v-if="st.duration_ms"> {{ st.duration_ms }} ms</span>
            <span class="muted tiny" v-if="st.status"> · {{ st.status }}</span>
            <div class="muted tiny" v-if="st.model || st.tool || st.tokens || st.channel_id">
              <template v-if="st.model">模型 {{ st.model }}</template>
              <template v-if="st.tool"> · 工具 {{ st.tool }}</template>
              <template v-if="st.tokens"> · {{ st.tokens }} tokens</template>
              <template v-if="st.channel_id"> · 渠道 {{ st.channel_id }}</template>
              <template v-if="st.prompt_version_id"> · 提示词版本 #{{ st.prompt_version_id }}</template>
            </div>
            <div class="muted tiny" v-if="st.type === 'retrieve'">命中 {{ st.hit_count || 0 }}<template v-if="(st.citation_ids || []).length"> · {{ st.citation_ids.join(' ') }}</template></div>
            <div class="muted tiny" v-if="st.summary">{{ st.summary }}</div>
          </div>
        </li>
      </ol>

      <h2 class="section-label">质量分</h2>
      <div v-if="!(data.scores || []).length" class="muted tiny">还没有分数。分数不进入用量和账单。</div>
      <div class="table-wrap" v-else>
        <table>
          <thead>
            <tr><th>名称</th><th>分数</th><th>来源</th><th>写入人</th><th>备注</th></tr>
          </thead>
          <tbody>
            <tr v-for="row in data.scores" :key="row.id || row.name">
              <td class="mono">{{ row.name }}</td>
              <td class="mono">{{ row.value }}</td>
              <td>{{ row.source }}</td>
              <td class="mono">{{ row.writer }}</td>
              <td>{{ row.note || '—' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <form class="toolbar" style="margin-top:12px;" @submit.prevent="addScore">
        <label style="margin:0;">名称
          <input v-model="score.name" placeholder="relevance" />
        </label>
        <label style="margin:0;">分数
          <input v-model="score.value" placeholder="4" />
        </label>
        <label class="grow" style="margin:0;">备注
          <input v-model="score.note" maxlength="240" placeholder="不贴对话正文" />
        </label>
        <button class="btn secondary" type="submit" :disabled="scoreBusy">记下</button>
        <button class="btn secondary" type="button" :disabled="scoreBusy" @click="addCitationScore">引用是否存在</button>
      </form>

      <h2 class="section-label" v-if="data.usage">用量</h2>
      <div class="stat-grid" v-if="data.usage" style="grid-template-columns: repeat(4, minmax(0,1fr));">
        <article class="stat-card">
          <div class="stat-kicker">模型</div>
          <div class="stat-value" style="font-size:16px;"><span class="mono">{{ data.usage.model }}</span></div>
        </article>
        <article class="stat-card">
          <div class="stat-kicker">tokens</div>
          <div class="stat-value"><span class="mono">{{ data.usage.total_tokens }}</span></div>
        </article>
        <article class="stat-card">
          <div class="stat-kicker">下游耗时</div>
          <div class="stat-value"><span class="mono">{{ data.usage.latency_ms }}</span><span class="stat-den">ms</span></div>
        </article>
        <article class="stat-card">
          <div class="stat-kicker">HTTP</div>
          <div class="stat-value"><span class="mono">{{ data.usage.status_code }}</span></div>
        </article>
      </div>

      <h2 class="section-label" v-if="ledger.length">账本</h2>
      <div class="table-wrap" v-if="ledger.length">
        <table>
          <thead>
            <tr><th>类型</th><th>金额</th><th>时间</th></tr>
          </thead>
          <tbody>
            <tr v-for="row in ledger" :key="row.id || row.type">
              <td>{{ row.type }}</td>
              <td class="mono">{{ row.amount }}</td>
              <td>{{ row.created_at || '—' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api'
import { hasCap } from '../auth'

const route = useRoute()
const requestId = ref('')
const data = ref(null)
const error = ref('')
const loading = ref(false)
const canUsage = computed(() => hasCap('usage.read'))
const canLedger = computed(() => hasCap('ledger.read'))
const spans = computed(() => data.value?.spans || [])
const steps = computed(() => data.value?.steps || [])
const score = ref({ name: 'relevance', value: '', note: '' })
const scoreBusy = ref(false)
const ledger = computed(() => {
  const items = data.value?.ledger
  return Array.isArray(items) ? items : []
})

function gateLabel(name) {
  return {
    request: '请求',
    auth: '鉴权',
    ratelimit: '限流',
    quota: '配额',
    validate: '校验',
    route: '选路',
    route_attempt: '选路尝试',
    freeze: '冻额',
    forward: '下游转发',
  }[name] || name
}

function stepLabel(type) {
  return { retrieve: '检索', generation: '模型', tool: '工具', guardrail: '内容安全' }[type] || type
}

function stepOff(st) {
  return st.status === 'error' || st.status === 'block'
}

async function addScore() {
  const id = requestId.value.trim()
  if (!id || !score.value.name.trim() || score.value.value === '') return
  scoreBusy.value = true
  error.value = ''
  try {
    await api.createQualityScore(id, {
      name: score.value.name.trim(),
      value: score.value.value,
      source: 'manual',
      note: score.value.note.trim(),
    })
    await lookup()
  } catch (e) {
    error.value = e.message
  } finally {
    scoreBusy.value = false
  }
}

async function addCitationScore() {
  const id = requestId.value.trim()
  if (!id) return
  scoreBusy.value = true
  error.value = ''
  try {
    await api.createQualityScore(id, { name: 'citation_ok', source: 'rule' })
    await lookup()
  } catch (e) {
    error.value = e.message
  } finally {
    scoreBusy.value = false
  }
}

function formatTime(iso) {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

async function lookup() {
  const id = requestId.value.trim()
  if (!id) return
  loading.value = true
  error.value = ''
  try {
    data.value = await api.getTrace(id)
  } catch (e) {
    data.value = null
    error.value = e.message
  } finally {
    loading.value = false
  }
}

onMounted(async () => {
  const q = route.query.request_id
  if (typeof q === 'string' && q) {
    requestId.value = q
    await lookup()
  }
})
</script>
