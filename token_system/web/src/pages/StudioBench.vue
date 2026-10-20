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
            <label>Seed</label>
            <input v-model="seed" placeholder="可选" />
          </div>
          <div class="param-row">
            <label>Negative Prompt</label>
            <textarea v-model="negative" placeholder="不希望出现的内容"></textarea>
          </div>
        </template>

        <template v-else-if="mode === 'video'">
          <div class="param-row">
            <label>Upload Image</label>
            <input type="file" accept="image/*" @change="onImage" />
            <p v-if="imageName" class="muted tiny">{{ imageName }}</p>
          </div>
          <div class="param-row">
            <label>Seed</label>
            <input v-model="seed" placeholder="可选" />
          </div>
          <div class="param-row">
            <label>Negative Prompt</label>
            <textarea v-model="negative" placeholder="排除字幕、低质、静止"></textarea>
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
            <img v-if="mediaUrl && mode === 'image'" :src="mediaUrl" alt="生成结果" />
            <video v-else-if="mediaUrl && mode === 'video'" :src="mediaUrl" controls></video>
            <span v-else>{{ mode === 'video' ? '上传参考图并发送提示词' : '发送提示词后显示结果' }}</span>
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
        <p class="disclaimer">内容由模型生成并按现有对话接口计费。图像、视频、语音的专用协议未单独开通，参数会随本次请求提交。</p>
      </section>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { loadGatewayModels, callChat, assistantText, explainGatewayError } from '../studio-call'
import { loadMappedModels } from '../mapped-models'

const route = useRoute()
const mode = computed(() => route.meta.studio || 'chat')
const ratios = ['1:1', '3:2', '9:16', '3:4', '16:9', '4:3']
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
const seed = ref('')
const negative = ref('')
const imageName = ref('')
const imageData = ref('')
const speed = ref(1)
const gain = ref(0)
const voice = ref('Alex')
const mediaUrl = ref('')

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
    models.value = await loadMappedModels()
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

function onImage(ev) {
  const file = ev.target.files?.[0]
  imageName.value = file?.name || ''
  imageData.value = ''
  if (!file) return
  const reader = new FileReader()
  reader.onload = () => { imageData.value = String(reader.result || '') }
  reader.readAsDataURL(file)
}

function contentOf() {
  if (mode.value === 'video' && imageData.value) {
    return [
      { type: 'text', text: prompt.value },
      { type: 'image_url', image_url: { url: imageData.value } },
    ]
  }
  return prompt.value
}

function bodyFor(target) {
  const body = {
    model: target,
    messages: [{ role: 'user', content: contentOf() }],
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
  if (mode.value === 'image' || mode.value === 'video') {
    body.image_size = imageSize.value
    if (seed.value) body.seed = seed.value
    if (negative.value.trim()) body.negative_prompt = negative.value.trim()
  }
  if (mode.value === 'speech') {
    body.voice = voice.value
    body.speed = Number(speed.value)
    body.gain_db = Number(gain.value)
  }
  return body
}

async function send() {
  if (mode.value === 'video' && !imageData.value) {
    error.value = '请先上传参考图。'
    return
  }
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
