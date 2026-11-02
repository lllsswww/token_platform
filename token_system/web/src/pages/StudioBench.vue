<template>
  <div>
    <p class="fee-banner">在线体验会对调用产生费用。<router-link to="/models">查看模型</router-link></p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div class="studio">
      <aside class="studio-side">
        <div class="param-row">
          <label>Model</label>
          <select v-model="model">
            <option value="" disabled>选择模型</option>
            <option v-for="id in models" :key="id" :value="id" :disabled="unusable(id)">{{ modelLabel(id) }}</option>
          </select>
          <p v-if="!models.length" class="muted tiny">模型广场里还没有已启用的映射。</p>
          <p v-else class="muted tiny">名单与模型广场相同。填入 Key 后，这把 Key 不能调用的模型会标出来。</p>
        </div>
        <div class="param-row">
          <label>API Key</label>
          <input v-model="apiKey" type="password" autocomplete="off" placeholder="sk-…" @change="loadModels" />
        </div>

        <template v-if="mode === 'chat'">
          <div class="param-row">
            <div class="param-num"><label>Max Tokens</label><input v-model.number="maxTokens" type="number" min="1" step="1" /></div>
            <input v-model.number="maxTokens" type="range" min="1" max="8192" />
          </div>
          <div class="param-row">
            <div class="param-num"><label>Temperature</label><input v-model.number="temperature" type="number" min="0" max="2" step="0.1" /></div>
            <input v-model.number="temperature" type="range" min="0" max="2" step="0.1" />
          </div>
          <div class="param-row">
            <div class="param-num"><label>Top-P</label><input v-model.number="topP" type="number" min="0" max="1" step="0.05" /></div>
            <input v-model.number="topP" type="range" min="0" max="1" step="0.05" />
          </div>
          <div class="param-row">
            <div class="param-num"><label>Top-K</label><input v-model.number="topK" type="number" min="0" max="100" step="1" /></div>
            <input v-model.number="topK" type="range" min="0" max="100" />
          </div>
          <div class="param-row">
            <div class="param-num"><label>Frequency Penalty</label><input v-model.number="frequency" type="number" min="0" max="2" step="0.1" /></div>
            <input v-model.number="frequency" type="range" min="0" max="2" step="0.1" />
          </div>
          <div class="param-row">
            <label>Enable Thinking</label>
            <select v-model="thinking">
              <option value="on">开</option>
              <option value="off">关</option>
            </select>
          </div>
          <div class="param-row">
            <label>Reasoning Effort</label>
            <select v-model="effort">
              <option value="low">Low</option>
              <option value="medium">Medium</option>
              <option value="high">High</option>
            </select>
          </div>
          <button class="btn secondary" type="button" @click="compare = !compare">{{ compare ? '取消对比' : '添加对比模型' }}</button>
          <div v-if="compare" class="param-row" style="margin-top:0.7rem;">
            <label>对比模型</label>
            <select v-model="compareModel">
              <option value="">选择</option>
              <option v-for="id in models" :key="id" :value="id" :disabled="unusable(id)">{{ modelLabel(id) }}</option>
            </select>
          </div>
        </template>

        <template v-else-if="mode === 'image'">
          <div class="param-row">
            <label>Image Size</label>
            <div class="ratio-row">
              <button v-for="ratio in ratios" :key="ratio" type="button" :class="{ on: imageSize === ratio }" @click="imageSize = ratio">{{ ratio }}</button>
            </div>
          </div>
          <div class="param-row">
            <label>张数 n</label>
            <input v-model.number="imageCount" type="number" min="1" max="15" step="1" />
          </div>
          <div class="param-row">
            <label>参考图 URL</label>
            <textarea v-model="referenceText" placeholder="每行一个 http(s) 地址，最多 10 张。不支持本地上传。"></textarea>
          </div>
        </template>

        <template v-else-if="mode === 'video'">
          <div class="param-row">
            <label>时长（秒）</label>
            <input v-model.number="seconds" type="number" min="1" max="60" step="1" />
          </div>
          <div class="param-row">
            <label>参考图 URL</label>
            <input v-model="referenceText" placeholder="可选，须是公网 http(s) 地址" />
          </div>
        </template>

        <template v-else>
          <div class="param-row">
            <div class="param-num"><label>语速</label><input v-model.number="speed" type="number" min="0.5" max="2" step="0.1" /></div>
            <input v-model.number="speed" type="range" min="0.5" max="2" step="0.1" />
          </div>
          <div class="param-row">
            <div class="param-num"><label>音量增益 (dB)</label><input v-model.number="gain" type="number" min="-10" max="10" step="0.5" /></div>
            <input v-model.number="gain" type="range" min="-10" max="10" step="0.5" />
          </div>
          <div class="param-row">
            <label>音色</label>
            <select v-model="voice">
              <option>Alex</option>
              <option>Bella</option>
              <option>Chris</option>
            </select>
          </div>
        </template>
      </aside>

      <section class="studio-stage">
        <strong>{{ model || '未选择模型' }}</strong>
        <div class="studio-log">
          <div v-if="mode === 'image' || mode === 'video'" class="media-frame">
            <template v-if="mode === 'image' && mediaUrls.length">
              <img v-for="url in mediaUrls" :key="url" :src="url" alt="生成结果" />
            </template>
            <video v-else-if="mediaUrl && mode === 'video'" :src="mediaUrl" controls></video>
            <span v-else>{{ mode === 'video' ? '发送提示词后查询任务' : '发送提示词后显示结果' }}</span>
          </div>
          <div v-else-if="mode === 'speech' && !messages.length" class="empty-art">
            <svg viewBox="0 0 120 80" aria-hidden="true"><rect x="18" y="28" width="84" height="36" rx="8" fill="#efeaff"/><circle cx="46" cy="46" r="6" fill="#6d4aff"/><rect x="58" y="40" width="28" height="4" rx="2" fill="#c4b6ff"/><rect x="58" y="48" width="18" height="4" rx="2" fill="#c4b6ff"/></svg>
            <p>输入文字后合成</p>
          </div>
          <template v-for="(msg, i) in messages" :key="i">
            <div class="bubble" :class="msg.role === 'user' ? 'user' : 'bot'">{{ msg.text }}</div>
          </template>
          <p v-if="compareText" class="bubble bot">对比 · {{ compareModel }}：{{ compareText }}</p>
        </div>
        <div class="suggest-row">
          <button v-for="hint in hints" :key="hint" class="chip" type="button" @click="prompt = hint">{{ hint }}</button>
        </div>
        <form class="studio-input" @submit.prevent="send">
          <textarea v-model="prompt" :placeholder="mode === 'speech' ? '输入要合成的文字' : '输入提示词…'" required></textarea>
          <button class="btn" type="submit" :disabled="loading || !model">{{ loading ? '请求中…' : '发送' }}</button>
        </form>
        <p class="disclaimer">{{ disclaimer }}</p>
      </section>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { loadGatewayModels, callChat, callImages, callVideo, getVideo, callSpeech, assistantText, explainGatewayError } from '../studio-call'
import { loadMappedModelMeta } from '../mapped-models'

const route = useRoute()
const mode = computed(() => route.meta.studio || 'chat')
const ratios = ['1:1', '3:2', '4:3', '16:9', '9:16', '3:4', '21:9']
const apiKey = ref('')
const models = ref([])
const callable = ref(null)
const model = ref('')
const prompt = ref('')
const loading = ref(false)
const error = ref('')
const messages = ref([])
const maxTokens = ref(8192)
const temperature = ref(1)
const topP = ref(1)
const topK = ref(50)
const frequency = ref(0)
const thinking = ref('on')
const effort = ref('high')
const compare = ref(false)
const compareModel = ref('')
const compareText = ref('')
const imageSize = ref('3:2')
const imageCount = ref(1)
const referenceText = ref('')
const seconds = ref(5)
const speed = ref(1)
const gain = ref(0)
const voice = ref('Alex')
const mediaUrl = ref('')
const mediaUrls = ref([])
const disclaimer = computed(() => {
  if (mode.value === 'image') return '图像走 POST /v1/images/generations，按生成张数计费。需要已发布的按张价格。'
  if (mode.value === 'video') return '视频走 POST /v1/videos。当前没有厂商适配时不会转发，也不会按对话接口计费。'
  if (mode.value === 'speech') return '语音合成还没有厂商适配，本次不会转发到对话接口。'
  return '文本对话走 POST /v1/chat/completions，按已发布的 token 价格计费。'
})

const hints = computed(() => {
  if (mode.value === 'image') return ['雨后的城市街景', '一只短毛猫坐在窗边', '暗色奇幻森林']
  if (mode.value === 'video') return ['人物缓缓转头', '树叶在风中摆动', '镜头缓慢推进']
  if (mode.value === 'speech') return ['今天天气不错，适合出门。', '请用平稳的语气读这段话。']
  return ['用三句话解释这段报错。', '为什么页面打不开？', '把下面的需求写成接口说明。']
})

function mediaFrom(text) {
  const found = String(text || '').match(/data:image\/[a-zA-Z0+]+;base64,[a-zA-Z0-9+/=]+|https?:\/\/\S+\.(?:png|jpe?g|webp|gif|mp4)/i)
  return found ? found[0] : ''
}

function unusable(id) {
  return !!callable.value && !callable.value.has(id)
}

function modelLabel(id) {
  return unusable(id) ? `${id}（当前 Key 不可调用）` : id
}

function pickModel() {
  const prefer = String(route.query.model || model.value || '')
  if (prefer && models.value.includes(prefer) && !unusable(prefer)) {
    model.value = prefer
    return
  }
  model.value = models.value.find((id) => !unusable(id)) || ''
}

async function loadModels() {
  error.value = ''
  try {
    const want = mode.value === 'chat' ? 'chat' : mode.value
    const rows = await loadMappedModelMeta()
    models.value = rows.filter((row) => (row.modality || 'chat') === want).map((row) => row.id)
  } catch (e) {
    error.value = e.message
    models.value = []
  }
  callable.value = null
  const key = apiKey.value.trim()
  if (key) {
    sessionStorage.setItem('playground_key', key)
    try {
      callable.value = new Set(await loadGatewayModels(key))
    } catch (e) {
      if (!error.value) error.value = e.message
    }
  }
  pickModel()
}

function referenceList() {
  return referenceText.value.split(/\s+/).map((item) => item.trim()).filter(Boolean)
}

function bodyFor(target) {
  const body = {
    model: target,
    messages: [{ role: 'user', content: prompt.value }],
    temperature: Number(temperature.value),
    top_p: Number(topP.value),
    max_tokens: Math.max(1, Math.round(Number(maxTokens.value) || 1)),
  }
  if (mode.value === 'chat') {
    body.top_k = Math.round(Number(topK.value) || 0)
    body.frequency_penalty = Number(frequency.value) || 0
    body.enable_thinking = thinking.value === 'on'
    body.reasoning_effort = effort.value
  }
  return body
}

function imageBody(target) {
  const body = {
    model: target,
    prompt: prompt.value,
    n: Math.min(15, Math.max(1, Math.round(Number(imageCount.value) || 1))),
    size: imageSize.value,
  }
  const urls = referenceList()
  if (urls.length) body.image_urls = urls
  return body
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

async function send() {
  const key = apiKey.value.trim()
  if (!key) {
    error.value = '请填写 API Key。'
    return
  }
  if (!model.value) {
    error.value = '请选择模型。'
    return
  }
  if (unusable(model.value)) {
    error.value = '当前 Key 不能调用这个模型。'
    return
  }
  loading.value = true
  error.value = ''
  compareText.value = ''
  const asked = prompt.value
  messages.value = [...messages.value, { role: 'user', text: asked }]
  try {
    if (mode.value === 'image') {
      const res = await callImages({ apiKey: key, body: imageBody(model.value) })
      if (!res.ok) {
        error.value = explainGatewayError(res.data, res.raw)
        return
      }
      const urls = (res.data?.data || []).map((item) => item?.url).filter(Boolean)
      mediaUrls.value = urls
      mediaUrl.value = urls[0] || ''
      messages.value = [...messages.value, { role: 'assistant', text: urls.length ? `已生成 ${urls.length} 张` : '（没有图片）' }]
    } else if (mode.value === 'video') {
      const body = { model: model.value, prompt: prompt.value, seconds: Math.max(1, Math.round(Number(seconds.value) || 1)) }
      const urls = referenceList().filter((item) => /^https?:\/\//i.test(item))
      if (urls.length) body.image_urls = urls
      const res = await callVideo({ apiKey: key, body })
      if (!res.ok) {
        error.value = explainGatewayError(res.data, res.raw)
        return
      }
      const taskID = res.data?.id
      if (!taskID) {
        messages.value = [...messages.value, { role: 'assistant', text: '任务已提交' }]
      } else {
        messages.value = [...messages.value, { role: 'assistant', text: `任务 ${taskID}：${res.data.status || 'queued'}` }]
        for (let i = 0; i < 90; i += 1) {
          await sleep(2000)
          const got = await getVideo({ apiKey: key, id: taskID })
          if (!got.ok) {
            error.value = explainGatewayError(got.data, got.raw)
            break
          }
          const status = got.data?.status || ''
          messages.value = [...messages.value.slice(0, -1), { role: 'assistant', text: `任务 ${taskID}：${status || 'queued'}` }]
          const url = got.data?.result?.url || got.data?.result?.video_url || ''
          if (url) mediaUrl.value = url
          if (status === 'done' || status === 'succeeded' || status === 'failed' || status === 'expired') {
            if (got.data?.error_message) error.value = got.data.error_message
            break
          }
        }
      }
    } else if (mode.value === 'speech') {
      const res = await callSpeech({
        apiKey: key,
        body: { model: model.value, input: prompt.value, voice: voice.value, speed: Number(speed.value) },
      })
      if (!res.ok) {
        error.value = explainGatewayError(res.data, res.raw)
        return
      }
      messages.value = [...messages.value, { role: 'assistant', text: '已收到语音结果' }]
    } else {
      const res = await callChat({ apiKey: key, body: bodyFor(model.value) })
      if (!res.ok) {
        error.value = explainGatewayError(res.data, res.raw)
        return
      }
      const text = assistantText(res.data) || res.raw || '（空响应）'
      messages.value = [...messages.value, { role: 'assistant', text }]
      mediaUrl.value = mediaFrom(text)
      if (compare.value && compareModel.value && compareModel.value !== model.value) {
        if (unusable(compareModel.value)) {
          compareText.value = '当前 Key 不能调用对比模型。'
        } else {
          const other = await callChat({ apiKey: key, body: bodyFor(compareModel.value) })
          compareText.value = other.ok ? (assistantText(other.data) || '（空响应）') : explainGatewayError(other.data, other.raw)
        }
      }
    }
    prompt.value = ''
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  apiKey.value = sessionStorage.getItem('playground_key') || ''
  if (route.query.model) model.value = String(route.query.model)
  loadModels()
})
</script>
