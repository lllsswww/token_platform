<template>
  <section class="card">
    <p class="lead tight">网关地址 <span class="mono">{{ gatewayURL }}</span>。这里走 Bearer sk- Key，不会带上管理端登录 Cookie。</p>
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
          <input
            v-model="model"
            list="models"
            required
            autocomplete="off"
            :placeholder="modelPlaceholder"
            :disabled="!apiKey.trim()"
          />
          <datalist id="models">
            <option v-for="m in models" :key="m" :value="m" />
          </datalist>
        </div>
        <div>
          <label>模式</label>
          <label class="check" style="margin-top: 8px;">
            <input v-model="stream" type="checkbox" />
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
      request_id <span class="mono">{{ meta.requestId || '—' }}</span>
      <a v-if="canReadUsage && meta.requestId" class="usage-link" href="#" @click.prevent="goUsage">在用量中查看</a>
      <a v-if="canReadLedger && meta.requestId" class="usage-link" href="#" @click.prevent="goLedger">在流水中查看</a>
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
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, gatewayURL } from '../api'
import { hasCap } from '../auth'

const router = useRouter()
const canReadUsage = computed(() => hasCap('usage.read'))
const canReadLedger = computed(() => hasCap('ledger.read'))

const models = ref([])
const model = ref('')
const apiKey = ref('')
const prompt = ref('你好，请回复一个字。')
const stream = ref(false)
const loading = ref(false)
const error = ref('')
const result = ref('')
const meta = ref({ requestId: '', channel: '', latencyMs: null, status: null })
const usage = ref(null)
const modelsLoading = ref(false)
let lastLoadedKey = ''

const modelPlaceholder = computed(() => {
  if (!apiKey.value.trim()) return '请先填写 API Key'
  if (modelsLoading.value) return '正在加载模型…'
  if (!models.value.length) return '暂无可用模型'
  return '输入关键字或点选模型'
})

onMounted(() => {
  model.value = ''
  result.value = ''
  error.value = ''
  meta.value = { requestId: '', channel: '', latencyMs: null, status: null }
  usage.value = null
  const saved = sessionStorage.getItem('playground_key')
  if (saved) {
    apiKey.value = saved
    loadModels()
  }
})

function onKeyChange() {
  if (apiKey.value.trim() === lastLoadedKey) return
  model.value = ''
  loadModels()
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
  meta.value = { requestId: '', channel: '', latencyMs: null, status: null }
  const t0 = performance.now()
  try {
    const key = apiKey.value.trim()
    sessionStorage.setItem('playground_key', key)
    const res = await fetch(`${gatewayURL}/v1/chat/completions`, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${key}`,
      },
      body: JSON.stringify({
        model: model.value,
        messages: [{ role: 'user', content: prompt.value }],
        stream: stream.value,
      }),
    })
    meta.value.status = res.status
    meta.value.requestId = res.headers.get('X-Request-Id') || ''
    meta.value.channel = res.headers.get('X-Target-Channel') || ''
    if (stream.value) {
      const reader = res.body.getReader()
      const dec = new TextDecoder()
      let text = ''
      while (true) {
        const { done, value } = await reader.read()
        if (done) break
        text += dec.decode(value, { stream: true })
        result.value = text
      }
      if (res.ok) usage.value = extractUsage(text, true)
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
        if (code === 'INSUFFICIENT_BALANCE') error.value = '余额不足，请求未转发。请先到账户页做测试充值。'
        else if (code === 'PRICE_UNAVAILABLE') error.value = '该模型还没有已发布的价格，请先到价格页发布。'
        else error.value = code
      }
      if (res.ok) usage.value = extractUsage(data, false)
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
  router.push({ path: '/usage', query: { request_id: meta.value.requestId } })
}

function goLedger() {
  if (!meta.value.requestId) return
  router.push({ path: '/ledger', query: { request_id: meta.value.requestId } })
}
</script>
