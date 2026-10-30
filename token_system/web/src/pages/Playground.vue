<template>
  <section class="card">
    <p class="lead tight">网关地址 <span class="mono">{{ gatewayURL }}</span>。chat / completions / embeddings 走同一套中间件。知识库只在 chat 下可用。接入代码见 <router-link to="/api-guide">文档中心</router-link>。</p>
    <div v-if="error" class="alert err">{{ error }}</div>

    <form @submit.prevent="send">
      <div>
        <label>API Key</label>
        <input
          v-model="apiKey"
          type="password"
          required
          autocomplete="off"
          placeholder="粘贴签发时展示的完整 sk- Key"
          @change="onKeyChange"
          @blur="onKeyChange"
        />
      </div>
      <div class="grid2" style="margin-top: 12px;">
        <div>
          <label>模型</label>
          <SearchSelect
            v-model="model"
            :options="modelSelectOptions"
            :placeholder="modelPlaceholder"
            search-placeholder="搜索或输入模型名"
            required
            allow-custom
            :disabled="!apiKey.trim()"
          />
        </div>
        <div>
          <label>协议</label>
          <select v-model="protocol">
            <option value="chat">chat/completions</option>
            <option value="completions">completions</option>
            <option value="embeddings">embeddings</option>
          </select>
        </div>
        <div>
          <label>知识库</label>
          <SearchSelect
            v-model="kbId"
            :options="kbOptions"
            placeholder="不使用"
            search-placeholder="搜索知识库"
            clearable
            empty-label="不使用"
            :disabled="!canUseKB || protocol !== 'chat'"
          />
          <p class="muted tiny" v-if="protocol !== 'chat'">知识库只用于 chat。</p>
          <p class="muted tiny" v-else-if="!canUseKB">当前账号没有知识库权限，只能直连对话。</p>
          <p class="muted tiny" v-else-if="!knowledgeBases.length">还没有知识库。到知识库页创建并上传文档。</p>
          <p class="muted tiny" v-else-if="kbId">勾选后，左边选的是用来生成回答的模型，可以随时换。</p>
        </div>
        <div>
          <label>模式</label>
          <label class="check" style="margin-top: 8px;">
            <input v-model="stream" type="checkbox" :disabled="protocol === 'embeddings'" />
            SSE 流式（结束帧再取 usage）
          </label>
        </div>
      </div>
      <div style="margin-top: 12px;">
        <label>Prompt</label>
        <textarea v-model="prompt" required placeholder="说一句话…"></textarea>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn" type="submit" :disabled="loading || !model">{{ loading ? '请求中…' : '发送' }}</button>
      </div>
    </form>
  </section>

  <section v-if="usage" class="card">
    <div class="usage-head">
      <h2 class="section-label" style="margin:0;">本次用量</h2>
      <span v-if="usage.incomplete" class="badge warn">usage 缺失，记 0</span>
      <span v-else-if="usage.recorded === true" class="badge on">计量已落库</span>
      <span v-else-if="usage.recorded === false" class="badge warn">已投递，用量稍后出现</span>
    </div>
    <div class="usage-strip">
      <div>
        <span class="muted">prompt</span>
        <strong class="mono">{{ usage.prompt_tokens }}</strong>
      </div>
      <div>
        <span class="muted">completion</span>
        <strong class="mono">{{ usage.completion_tokens }}</strong>
      </div>
      <div>
        <span class="muted">total</span>
        <strong class="mono">{{ usage.total_tokens }}</strong>
      </div>
      <div>
        <span class="muted">耗时</span>
        <strong class="mono">{{ meta.latencyMs != null ? meta.latencyMs + ' ms' : '—' }}</strong>
      </div>
    </div>
    <p class="muted tiny" style="margin:10px 0 0;">
      <span class="muted">request_id <span class="mono">{{ meta.requestId || '—' }}</span></span>
      <span v-if="extras.step_count" class="muted"> · {{ extras.step_count }} 步</span>
      <span v-if="extras.tool_call_count" class="muted"> · {{ extras.tool_call_count }} 次工具</span>
      <a v-if="canReadUsage && meta.requestId" class="usage-link" href="#" @click.prevent="goUsage">在用量中查看</a>
      <a v-if="canReadLedger && meta.requestId" class="usage-link" href="#" @click.prevent="goLedger">在流水中查看</a>
      <a v-if="canReadTrace && meta.requestId" class="usage-link" href="#" @click.prevent="goTrace">在时间线中查看</a>
      <span class="muted">网关只投递 Kafka，落库由计量服务完成；扣费由计费域异步结算。</span>
    </p>
  </section>

  <section v-if="meta.requestId || result" class="card">
    <div class="meta">
      <span>X-Request-Id：<span class="mono">{{ meta.requestId || '-' }}</span></span>
      <span>X-Target-Channel：<span class="mono">{{ meta.channel || '-' }}</span></span>
      <span>耗时：{{ meta.latencyMs != null ? meta.latencyMs + ' ms' : '-' }}</span>
      <span>HTTP：{{ meta.status || '-' }}</span>
    </div>
    <pre class="result">{{ result }}</pre>
  </section>

  <section v-if="extras.citations.length || extras.trace.length" class="card">
    <div class="playground-split">
      <div v-if="extras.citations.length">
        <h2 class="section-label">引用片段</h2>
        <article v-for="c in extras.citations" :key="c.id" class="cite-card">
          <div class="cite-head">
            <span class="badge tone-available">{{ c.id }}</span>
            <span class="muted tiny mono">chunk {{ c.chunk_id }}</span>
          </div>
          <p>{{ c.snippet }}</p>
        </article>
      </div>
      <div v-if="extras.trace.length">
        <h2 class="section-label">步骤</h2>
        <ol class="step-list">
          <li v-for="st in extras.trace" :key="st.index + '-' + st.kind + '-' + (st.tool || '')">
            <span class="badge" :class="st.kind === 'tool' ? 'warn' : 'on'">{{ st.kind === 'tool' ? (st.tool || 'tool') : '模型' }}</span>
            <span class="muted tiny" v-if="st.tokens">{{ st.tokens }} tok</span>
            <p>{{ st.content || '—' }}</p>
          </li>
        </ol>
      </div>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, gatewayURL } from '../api'
import { hasCap } from '../auth'
import SearchSelect from '../components/SearchSelect.vue'
import { stringOptions } from '../select-options'

const router = useRouter()
const canReadUsage = computed(() => hasCap('usage.read'))
const canReadLedger = computed(() => hasCap('ledger.read'))
const canReadTrace = computed(() => hasCap('trace.read'))
const canUseKB = computed(() => hasCap('kb.read'))

const models = ref([])
const model = ref('')
const protocol = ref('chat')
const kbId = ref('')
const knowledgeBases = ref([])
const apiKey = ref('')
const prompt = ref('你好，请回复一个字。')
const stream = ref(false)
const loading = ref(false)
const error = ref('')
const result = ref('')
const meta = ref({ requestId: '', channel: '', latencyMs: null, status: null })
const usage = ref(null)
const extras = ref({ citations: [], trace: [], step_count: 0, tool_call_count: 0 })
const modelsLoading = ref(false)
let lastLoadedKey = ''

const modelPlaceholder = computed(() => {
  if (!apiKey.value.trim()) return '请先填写 API Key'
  if (modelsLoading.value) return '正在加载模型…'
  if (!models.value.length) return '暂无可用模型'
  return '输入关键字或点选模型'
})
const modelSelectOptions = computed(() => stringOptions(models.value))
const kbOptions = computed(() => knowledgeBases.value.map((kb) => ({
  value: String(kb.id),
  label: kb.name,
  hint: kb.index_status === 'ready' ? '' : '未就绪',
  disabled: kb.index_status !== 'ready',
  search: `${kb.id} ${kb.name} ${kb.index_status || ''}`,
})))

onMounted(() => {
  model.value = ''
  result.value = ''
  error.value = ''
  meta.value = { requestId: '', channel: '', latencyMs: null, status: null }
  usage.value = null
  extras.value = { citations: [], trace: [], step_count: 0, tool_call_count: 0 }
  const saved = sessionStorage.getItem('playground_key')
  if (saved) {
    apiKey.value = saved
    loadModels()
  }
  loadKnowledgeBases()
})

function onKeyChange() {
  if (apiKey.value.trim() === lastLoadedKey) return
  model.value = ''
  loadModels()
}

async function loadKnowledgeBases() {
  if (!canUseKB.value) {
    knowledgeBases.value = []
    return
  }
  try {
    knowledgeBases.value = (await api.listKnowledgeBases()).items || []
  } catch {
    knowledgeBases.value = []
  }
}

async function loadModels() {
  const key = apiKey.value.trim()
  lastLoadedKey = key
  models.value = []
  if (!key) {
    model.value = ''
    return
  }
  sessionStorage.setItem('playground_key', key)
  modelsLoading.value = true
  try {
    const res = await fetch(`${gatewayURL}/v1/models`, {
      headers: { Authorization: `Bearer ${key}` },
    })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) {
      error.value = data?.error?.code || res.statusText
      return
    }
    error.value = ''
    models.value = (data.data || []).map((m) => m.id).filter(Boolean)
  } catch (e) {
    error.value = e.message
  } finally {
    modelsLoading.value = false
  }
}

async function send() {
  if (!model.value) {
    error.value = '请选择模型'
    return
  }
  loading.value = true
  error.value = ''
  result.value = ''
  usage.value = null
  extras.value = { citations: [], trace: [], step_count: 0, tool_call_count: 0 }
  meta.value = { requestId: '', channel: '', latencyMs: null, status: null }
  const t0 = performance.now()
  try {
    const key = apiKey.value.trim()
    sessionStorage.setItem('playground_key', key)
    const useStream = protocol.value !== 'embeddings' && stream.value
    const payload = { model: model.value }
    let path = '/v1/chat/completions'
    if (protocol.value === 'completions') {
      path = '/v1/completions'
      payload.prompt = prompt.value
      payload.stream = useStream
    } else if (protocol.value === 'embeddings') {
      path = '/v1/embeddings'
      payload.input = prompt.value
    } else {
      payload.messages = [{ role: 'user', content: prompt.value }]
      payload.stream = useStream
      if (kbId.value) {
        const entry = await api.getAIEntry()
        payload.generation_model = model.value
        payload.knowledge_base_id = Number(kbId.value)
        payload.model = entry.public_model
      }
    }
    const res = await fetch(`${gatewayURL}${path}`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${key}`,
        'X-Request-Id': crypto.randomUUID(),
      },
      body: JSON.stringify(payload),
    })
    meta.value.status = res.status
    meta.value.requestId = res.headers.get('X-Request-Id') || ''
    meta.value.channel = res.headers.get('X-Target-Channel') || ''
    if (useStream) {
      const reader = res.body.getReader()
      const dec = new TextDecoder()
      let text = ''
      while (true) {
        const { done, value } = await reader.read()
        if (done) break
        text += dec.decode(value, { stream: true })
        result.value = text
      }
      if (res.ok) {
        usage.value = extractUsage(text, true)
        extras.value = extractExtrasFromSSE(text)
      }
    } else {
      const raw = await res.text()
      let data
      try {
        data = JSON.parse(raw)
        result.value = JSON.stringify(data, null, 2)
      } catch {
        data = null
        result.value = raw || '(empty body)'
      }
      if (!res.ok && data?.error?.code) {
        const code = data.error.code
        if (code === 'INSUFFICIENT_BALANCE') error.value = '余额不足，请求未转发。请先到充值页入账。'
        else if (code === 'CREDIT_LIMIT_EXCEEDED') error.value = '后付费信用额度不足，请求未转发。'
        else if (code === 'TENANT_INACTIVE') error.value = '租户已停用或欠费停用，请求未进入 Freeze。'
        else if (code === 'PRICE_UNAVAILABLE') error.value = '该模型还没有已发布的价格。'
        else if (code === 'AGENT_STEP_LIMITED') error.value = 'Agent 超过步数上限，已停止。到 Agent 页调大 max_steps。'
        else if (code === 'KNOWLEDGE_BASE_UNAVAILABLE') error.value = '知识库未就绪或检索失败。请先把文档索引到「就绪」。'
        else if (code === 'VALIDATION_ERROR') error.value = data.error.message || '参数超出校验规则，请求未转发。'
        else if (code === 'MODEL_NOT_AUTHORIZED') error.value = '当前 Key 未被授权调用该模型。'
        else if (code === 'MODEL_OFFLINE') error.value = '该模型已下架，不是探活失败。'
        else if (code === 'INVALID_REQUEST') error.value = data.error.message || '请求格式不合法。'
        else error.value = code
      }
      if (res.ok) {
        usage.value = extractUsage(data, false)
        extras.value = extractExtras(data)
      }
    }
  } catch (e) {
    error.value = e.message
  } finally {
    meta.value.latencyMs = Math.round(performance.now() - t0)
    loading.value = false
  }
  if (usage.value && canReadUsage.value && meta.value.requestId) {
    const recorded = await waitRecorded(meta.value.requestId)
    if (usage.value) usage.value = { ...usage.value, recorded }
  }
}

function extractUsage(payload, isStream) {
  const empty = { prompt_tokens: 0, completion_tokens: 0, total_tokens: 0, incomplete: true, recorded: null }
  try {
    if (isStream) {
      const text = String(payload || '')
      let last = null
      for (const line of text.split('\n')) {
        const trimmed = line.trim()
        if (!trimmed.startsWith('data:')) continue
        const data = trimmed.slice(5).trim()
        if (!data || data === '[DONE]') continue
        const obj = JSON.parse(data)
        if (obj?.usage) last = obj.usage
      }
      if (!last) return empty
      return {
        prompt_tokens: last.prompt_tokens || 0,
        completion_tokens: last.completion_tokens || 0,
        total_tokens: last.total_tokens || (last.prompt_tokens || 0) + (last.completion_tokens || 0),
        incomplete: false,
        recorded: null,
      }
    }
    const usageObj = payload?.usage
    if (!usageObj) return empty
    return {
      prompt_tokens: usageObj.prompt_tokens || 0,
      completion_tokens: usageObj.completion_tokens || 0,
      total_tokens: usageObj.total_tokens || (usageObj.prompt_tokens || 0) + (usageObj.completion_tokens || 0),
      incomplete: false,
      recorded: null,
    }
  } catch {
    return empty
  }
}

function extractExtras(payload) {
  const empty = { citations: [], trace: [], step_count: 0, tool_call_count: 0 }
  if (!payload || typeof payload !== 'object') return empty
  return {
    citations: Array.isArray(payload.citations) ? payload.citations : [],
    trace: Array.isArray(payload.trace) ? payload.trace : [],
    step_count: payload.step_count || payload.ai_meta?.step_count || 0,
    tool_call_count: payload.tool_call_count || payload.ai_meta?.tool_call_count || 0,
  }
}

function extractExtrasFromSSE(text) {
  let last = { citations: [], trace: [], step_count: 0, tool_call_count: 0 }
  for (const line of String(text || '').split('\n')) {
    const trimmed = line.trim()
    if (!trimmed.startsWith('data:')) continue
    const data = trimmed.slice(5).trim()
    if (!data || data === '[DONE]') continue
    try {
      const obj = JSON.parse(data)
      const got = extractExtras(obj)
      if (got.citations.length || got.trace.length || got.step_count) last = got
    } catch { /* ignore */ }
  }
  return last
}

async function waitRecorded(requestId) {
  for (let i = 0; i < 20; i++) {
    try {
      const row = await api.getUsage(requestId)
      if (row?.request_id === requestId) return true
    } catch {
      await new Promise((r) => setTimeout(r, 400))
    }
  }
  return false
}

function goUsage() {
  if (!meta.value.requestId) return
  router.push({ path: '/account-center', query: { section: 'usage', request_id: meta.value.requestId } })
}

function goLedger() {
  if (!meta.value.requestId) return
  router.push({ path: '/ledger', query: { request_id: meta.value.requestId } })
}

function goTrace() {
  if (!meta.value.requestId) return
  router.push({ path: '/traces', query: { request_id: meta.value.requestId } })
}
</script>
