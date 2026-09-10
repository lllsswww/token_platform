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
            SSE 透传（不解析 usage）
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
import { gatewayURL } from '../api'

const models = ref([])
const model = ref('')
const apiKey = ref('')
const prompt = ref('你好，请回复一个字。')
const stream = ref(false)
const loading = ref(false)
const error = ref('')
const result = ref('')
const meta = ref({ requestId: '', channel: '', latencyMs: null, status: null })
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
      if (!res.ok && data?.error?.code) error.value = data.error.code
    }
  } catch (e) {
    error.value = e.message
  } finally {
    meta.value.latencyMs = Math.round(performance.now() - t0)
    loading.value = false
  }
}
</script>
