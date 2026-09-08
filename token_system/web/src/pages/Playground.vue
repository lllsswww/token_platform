<template>
  <section class="card">
    <h1>试调用</h1>
    <p class="lead">请求打到网关 <span class="mono">{{ gatewayURL }}</span>，走与真实客户端相同的转发路径。</p>
    <div v-if="error" class="alert err">{{ error }}</div>

    <form @submit.prevent="send">
      <div class="grid2">
        <div>
          <label>模型</label>
          <input v-model="model" list="models" placeholder="选择或输入 public_model" />
          <datalist id="models">
            <option v-for="m in models" :key="m" :value="m" />
          </datalist>
        </div>
        <div>
          <label>模式</label>
          <label class="row" style="margin-top: 8px;">
            <input v-model="stream" type="checkbox" style="width:auto;" />
            SSE 透传（不解析 usage）
          </label>
        </div>
      </div>
      <div style="margin-top: 12px;">
        <label>Prompt</label>
        <textarea v-model="prompt" required placeholder="说一句话…"></textarea>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn" type="submit" :disabled="loading">{{ loading ? '请求中…' : '发送' }}</button>
      </div>
    </form>
  </section>

  <section v-if="meta.requestId || result" class="card">
    <div class="meta">
      <span>X-Request-Id：<span class="mono">{{ meta.requestId || '-' }}</span></span>
      <span>耗时：{{ meta.latencyMs != null ? meta.latencyMs + ' ms' : '-' }}</span>
      <span>HTTP：{{ meta.status || '-' }}</span>
    </div>
    <pre class="result">{{ result }}</pre>
  </section>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { api, gatewayURL } from '../api'

const models = ref([])
const model = ref('')
const prompt = ref('你好，请回复一个字。')
const stream = ref(false)
const loading = ref(false)
const error = ref('')
const result = ref('')
const meta = ref({ requestId: '', latencyMs: null, status: null })

onMounted(async () => {
  try {
    const data = await api.listRoutes()
    const set = new Set()
    for (const r of data.items || []) {
      if (r.status === 'enabled' && r.channel_status === 'enabled') set.add(r.public_model)
    }
    models.value = [...set]
    if (!model.value && models.value.length) model.value = models.value[0]
  } catch (e) {
    error.value = e.message
  }
})

async function send() {
  loading.value = true
  error.value = ''
  result.value = ''
  meta.value = { requestId: '', latencyMs: null, status: null }
  const t0 = performance.now()
  try {
    const res = await fetch(`${gatewayURL}/v1/chat/completions`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        model: model.value,
        messages: [{ role: 'user', content: prompt.value }],
        stream: stream.value,
      }),
    })
    meta.value.status = res.status
    meta.value.requestId = res.headers.get('X-Request-Id') || ''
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
      const data = await res.json().catch(async () => ({ raw: await res.text() }))
      result.value = JSON.stringify(data, null, 2)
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
