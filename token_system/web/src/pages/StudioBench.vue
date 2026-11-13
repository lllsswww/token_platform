<template>
  <!-- 文本对话：对齐图像生成页的可迁移交互 -->
  <div v-if="mode === 'chat'" class="image-studio-page">
    <p v-if="showFeeBanner" class="fee-banner image-studio-fee">
      <span>在线体验会对调用产生费用。<router-link to="/models">查看模型</router-link></span>
      <button type="button" class="image-studio-fee-close" aria-label="关闭费用提示" @click="dismissFeeBanner">×</button>
    </p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div class="image-studio chat-studio">
      <aside class="image-studio-side">
        <div class="image-studio-chats">
          <div class="image-studio-chats-head">
            <strong>对话</strong>
            <button class="btn secondary" type="button" :disabled="loading || conversationBusy" @click="createNewConversation">新对话</button>
          </div>
          <p v-if="conversationNote" class="muted tiny">{{ conversationNote }}</p>
          <div class="image-studio-chat-list">
            <div
              v-for="item in conversations"
              :key="item.id"
              class="image-studio-chat-item"
              :class="{ on: activeConversationId === item.id }"
            >
              <button
                type="button"
                class="image-studio-chat-main"
                :disabled="loading || conversationBusy"
                @click="selectConversation(item.id)"
              >
                <span>{{ item.title || '新对话' }}</span>
                <span class="muted tiny">{{ relativeTime(item.updated_at || item.created_at) }}</span>
              </button>
              <div class="image-studio-chat-actions">
                <button type="button" :disabled="conversationBusy" @click.stop="renameConversation(item)">改名</button>
                <button type="button" :disabled="conversationBusy" @click.stop="deleteConversation(item)">删除</button>
              </div>
            </div>
          </div>
        </div>

        <div v-if="balanceKnown" class="image-studio-balance">
          <span>可用约 ¥{{ formatMoney(balanceTotal) }}</span>
          <router-link v-if="canRecharge" to="/recharges">充值</router-link>
        </div>

        <div class="param-row">
          <label>模型</label>
          <select v-model="model" @change="onModelChange">
            <option value="" disabled>选择模型</option>
            <option v-for="id in models" :key="id" :value="id" :disabled="unusable(id)">{{ modelLabel(id) }}</option>
          </select>
          <p v-if="!models.length" class="muted tiny">模型广场里还没有已启用的映射。</p>
          <p v-else class="muted tiny">名单与模型广场相同。填入 Key 后，这把 Key 不能调用的模型会标出来。</p>
          <p v-if="keyChip" class="image-studio-chip">{{ keyChip }}</p>
          <p v-if="priceHint && model" class="muted tiny">{{ priceHint }}</p>
        </div>

        <div class="param-row">
          <label>API Key</label>
          <div class="image-studio-key">
            <input v-model="apiKey" :type="showKey ? 'text' : 'password'" autocomplete="off" placeholder="sk-…" @change="loadModels" />
            <button type="button" class="pwd-toggle" :aria-label="showKey ? '隐藏 Key' : '显示 Key'" :aria-pressed="showKey" @click="showKey = !showKey">{{ showKey ? '隐' : '显' }}</button>
          </div>
        </div>

        <div class="param-row">
          <div class="param-num"><label>最大 Tokens</label><input v-model.number="maxTokens" type="number" min="1" step="1" @change="persistPrefs" /></div>
          <input v-model.number="maxTokens" type="range" min="1" max="8192" @change="persistPrefs" />
        </div>
        <div class="param-row">
          <div class="param-num"><label>温度</label><input v-model.number="temperature" type="number" min="0" max="2" step="0.1" @change="persistPrefs" /></div>
          <input v-model.number="temperature" type="range" min="0" max="2" step="0.1" @change="persistPrefs" />
        </div>
        <div class="param-row">
          <div class="param-num"><label>Top-P</label><input v-model.number="topP" type="number" min="0" max="1" step="0.05" @change="persistPrefs" /></div>
          <input v-model.number="topP" type="range" min="0" max="1" step="0.05" @change="persistPrefs" />
        </div>
        <div class="param-row">
          <div class="param-num"><label>Top-K</label><input v-model.number="topK" type="number" min="0" max="100" step="1" @change="persistPrefs" /></div>
          <input v-model.number="topK" type="range" min="0" max="100" @change="persistPrefs" />
        </div>
        <div class="param-row">
          <div class="param-num"><label>频率惩罚</label><input v-model.number="frequency" type="number" min="0" max="2" step="0.1" @change="persistPrefs" /></div>
          <input v-model.number="frequency" type="range" min="0" max="2" step="0.1" @change="persistPrefs" />
        </div>
        <div class="param-row">
          <label>开启思考</label>
          <select v-model="thinking" @change="persistPrefs">
            <option value="on">开</option>
            <option value="off">关</option>
          </select>
        </div>
        <div class="param-row">
          <label>推理强度</label>
          <select v-model="effort" @change="persistPrefs">
            <option value="low">低</option>
            <option value="medium">中</option>
            <option value="high">高</option>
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
        <button class="btn link" type="button" style="margin-top:0.55rem;" @click="resetParams">重置参数</button>
      </aside>

      <section class="image-studio-stage">
        <div v-if="paramSummary" class="image-studio-summary" aria-live="polite">{{ paramSummary }}</div>
        <div ref="logEl" class="image-studio-log" @scroll="onLogScroll">
          <div v-if="!turns.length" class="image-studio-empty">
            <p class="image-studio-empty-title">试试这些话题</p>
            <div class="image-studio-inspire">
              <button v-for="card in inspireCards" :key="card.title" type="button" class="image-studio-inspire-card" :style="{ '--swatch': card.color }" @click="applyInspire(card)">
                <span class="image-studio-inspire-swatch" aria-hidden="true"></span>
                <strong>{{ card.title }}</strong>
                <span>{{ card.prompt }}</span>
              </button>
            </div>
          </div>
          <template v-for="(turn, ti) in turns" :key="turn.id">
            <div v-if="turn.role === 'user'" class="image-studio-bubble user" :style="enterDelay(ti)">{{ turn.text }}</div>
            <div v-else class="image-studio-bubble bot image-studio-reply" :style="enterDelay(ti)">
              <div class="image-studio-meta">
                <span>{{ turnMeta(turn) }}</span>
              </div>
              <div v-if="turn.status === 'pending'" class="image-studio-pending">
                <div class="image-studio-pending-bar">
                  <span>{{ pendingLabel(turn) }}</span>
                  <button class="btn secondary" type="button" @click="stopWait">停止等待</button>
                </div>
              </div>
              <template v-else-if="turn.status === 'error'">
                <p class="image-studio-error-text">{{ turn.errorText }}</p>
                <button class="btn secondary" type="button" @click="retryTurn(turn)">重试</button>
              </template>
              <template v-else>
                <div class="chat-studio-text">{{ turn.text }}</div>
                <p v-if="turn.compareText" class="chat-studio-compare">对比 · {{ turn.compareModel }}：{{ turn.compareText }}</p>
                <div class="image-studio-actions">
                  <button class="btn secondary" type="button" @click="copyTurn(turn)">复制</button>
                  <button class="btn secondary" type="button" @click="replayTurn(turn)">再问一遍</button>
                  <button class="btn secondary" type="button" @click="removeTurn(turn)">移除</button>
                </div>
              </template>
            </div>
          </template>
        </div>
        <button v-if="showJumpLatest" class="image-studio-jump chat-studio-jump" type="button" @click="jumpLatest">↓ 回到最新</button>

        <div class="image-studio-styles">
          <button v-for="hint in quickHints" :key="hint" type="button" class="chip" @click="prompt = hint">{{ hint }}</button>
        </div>
        <form class="image-studio-form" @submit.prevent="send()">
          <textarea ref="promptEl" v-model="prompt" placeholder="输入消息…" @keydown="onPromptKey"></textarea>
          <p class="image-studio-count">已输入 {{ promptCount }} 字</p>
          <p v-if="composerNote" class="muted tiny">{{ composerNote }}</p>
          <p v-if="balanceWarn" class="image-studio-balance-warn">{{ balanceWarn }}</p>
          <div class="image-studio-send">
            <span v-if="estimateLabel" class="image-studio-estimate">{{ estimateLabel }}</span>
            <button class="btn" type="submit" :disabled="sendDisabled">{{ sendLabel }}</button>
            <button v-if="loading" class="btn secondary" type="button" @click="stopWait">停止等待</button>
          </div>
        </form>
        <details class="image-studio-help">
          <summary>计费说明</summary>
          <p>文本对话走 POST /v1/chat/completions，按已发布的 token 价格计费。预估按当前输入与 max_tokens 上限粗算，实际以网关结算为准。</p>
        </details>
      </section>
    </div>
  </div>

  <!-- 视频 / 语音：保持轻量舞台，仅带入少量通用体验 -->
  <div v-else>
    <p v-if="showFeeBanner" class="fee-banner image-studio-fee">
      <span>在线体验会对调用产生费用。<router-link to="/models">查看模型</router-link></span>
      <button type="button" class="image-studio-fee-close" aria-label="关闭费用提示" @click="dismissFeeBanner">×</button>
    </p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div class="studio">
      <aside class="studio-side">
        <div class="param-row">
          <label>模型</label>
          <select v-model="model">
            <option value="" disabled>选择模型</option>
            <option v-for="id in models" :key="id" :value="id" :disabled="unusable(id)">{{ modelLabel(id) }}</option>
          </select>
          <p v-if="!models.length" class="muted tiny">模型广场里还没有已启用的映射。</p>
          <p v-else class="muted tiny">名单与模型广场相同。填入 Key 后，这把 Key 不能调用的模型会标出来。</p>
        </div>
        <div class="param-row">
          <label>API Key</label>
          <div class="image-studio-key">
            <input v-model="apiKey" :type="showKey ? 'text' : 'password'" autocomplete="off" placeholder="sk-…" @change="loadModels" />
            <button type="button" class="pwd-toggle" :aria-label="showKey ? '隐藏 Key' : '显示 Key'" :aria-pressed="showKey" @click="showKey = !showKey">{{ showKey ? '隐' : '显' }}</button>
          </div>
        </div>

        <template v-if="mode === 'video'">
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
          <div v-if="mode === 'video'" class="media-frame">
            <video v-if="mediaUrl" :src="mediaUrl" controls></video>
            <span v-else>发送提示词后查询任务</span>
          </div>
          <div v-else-if="mode === 'speech' && !messages.length" class="empty-art">
            <svg viewBox="0 0 120 80" aria-hidden="true"><rect x="18" y="28" width="84" height="36" rx="8" fill="#efeaff"/><circle cx="46" cy="46" r="6" fill="#6d4aff"/><rect x="58" y="40" width="28" height="4" rx="2" fill="#c4b6ff"/><rect x="58" y="48" width="18" height="4" rx="2" fill="#c4b6ff"/></svg>
            <p>输入文字后合成</p>
          </div>
          <template v-for="(msg, i) in messages" :key="i">
            <div class="bubble" :class="msg.role === 'user' ? 'user' : 'bot'">{{ msg.text }}</div>
          </template>
        </div>
        <div class="suggest-row">
          <button v-for="hint in hints" :key="hint" class="chip" type="button" @click="prompt = hint">{{ hint }}</button>
        </div>
        <form class="studio-input" @submit.prevent="sendMedia">
          <textarea v-model="prompt" :placeholder="mode === 'speech' ? '输入要合成的文字' : '输入提示词…'" required></textarea>
          <button class="btn" type="submit" :disabled="loading || !model">{{ loading ? '请求中…' : '发送' }}</button>
        </form>
        <p class="disclaimer">{{ disclaimer }}</p>
      </section>
    </div>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api'
import { hasCap } from '../auth'
import { loadMappedModelMeta, loadMappedPrices } from '../mapped-models'
import { millionPriceLabel } from '../token-price'
import { loadGatewayModels, callChat, callVideo, getVideo, callSpeech, assistantText, explainGatewayError, runeCount } from '../studio-call'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask: askConfirm, askText } = useConfirm()
const toast = useToast()

const prefsKey = 'studio_chat_prefs'
const feeDismissKey = 'studio_fee_banner_dismissed'
const inspireCards = [
  { title: '解释报错', prompt: '用三句话解释这段报错，并给出最可能的修复方向。', color: '#f6d9a8' },
  { title: '排障清单', prompt: '页面打不开时，按优先级给出排查步骤。', color: '#d9e2ec' },
  { title: '接口说明', prompt: '把下面的需求写成清晰的接口说明（路径、方法、请求与响应字段）。', color: '#d4c4ff' },
  { title: '代码审阅', prompt: '审阅这段代码的风险点，按严重程度列出。', color: '#e8e6e1' },
  { title: '改写润色', prompt: '把下面这段话改得更简洁专业，保留原意。', color: '#f5c6d0' },
  { title: '对比分析', prompt: '比较两种方案的取舍，给出推荐与理由。', color: '#c9e7d8' },
]
const quickHints = ['用三句话解释这段报错。', '为什么页面打不开？', '把下面的需求写成接口说明。']
const defaultParams = () => ({
  maxTokens: 8192,
  temperature: 1,
  topP: 1,
  topK: 50,
  frequency: 0,
  thinking: 'on',
  effort: 'high',
})

const route = useRoute()
const mode = computed(() => route.meta.studio || 'chat')
const apiKey = ref('')
const showKey = ref(false)
const models = ref([])
const callable = ref(null)
const model = ref('')
const prompt = ref('')
const promptEl = ref(null)
const loading = ref(false)
const error = ref('')
const composerNote = ref('')
const turns = ref([])
const messages = ref([])
const logEl = ref(null)
const stickToBottom = ref(true)
const showJumpLatest = ref(false)
const maxTokens = ref(8192)
const temperature = ref(1)
const topP = ref(1)
const topK = ref(50)
const frequency = ref(0)
const thinking = ref('on')
const effort = ref('high')
const compare = ref(false)
const compareModel = ref('')
const referenceText = ref('')
const seconds = ref(5)
const speed = ref(1)
const gain = ref(0)
const voice = ref('Alex')
const mediaUrl = ref('')
const showFeeBanner = ref(localStorage.getItem(feeDismissKey) !== '1')
const priceByModel = ref({})
const balanceTotal = ref(0)
const balanceKnown = ref(false)
const canRecharge = computed(() => hasCap('recharge.read'))
const conversations = ref([])
const activeConversationId = ref('')
const conversationNote = ref('')
const conversationBusy = ref(false)
const replaying = ref(false)
let abortCtrl = null
let waitTimer = 0
let waitGen = 0
let suppressModelWatch = false
let persistTimer = 0

const promptCount = computed(() => runeCount(prompt.value))
const sendDisabled = computed(() => loading.value || !model.value || !String(prompt.value || '').trim())
const sendLabel = computed(() => (replaying.value ? '再次发送' : '发送'))
const keyChip = computed(() => {
  if (!apiKey.value.trim() || !callable.value) return ''
  return `可调用 ${[...callable.value].filter((id) => models.value.includes(id)).length} 个对话模型`
})
const tokenPrice = computed(() => priceByModel.value[model.value] || null)
const priceHint = computed(() => {
  const row = tokenPrice.value
  if (!row) return model.value ? '当前模型未找到 token 定价，调用时可能返回未定价。' : ''
  const inn = Number(row.input_price) > 0 ? `入 ${millionPriceLabel(row.input_price)}` : ''
  const out = Number(row.output_price) > 0 ? `出 ${millionPriceLabel(row.output_price)}` : ''
  return [inn, out].filter(Boolean).join(' · ') || '未定价'
})
const estimateAmount = computed(() => {
  const row = tokenPrice.value
  if (!row) return null
  const inn = Number(row.input_price)
  const out = Number(row.output_price)
  if (!Number.isFinite(inn) || inn < 0) return null
  // stored as 元 / 1K tokens
  const inTokens = Math.max(1, Math.ceil(promptCount.value / 4))
  const outTokens = Math.max(1, Math.round(Number(maxTokens.value) || 1))
  const outPrice = Number.isFinite(out) && out >= 0 ? out : 0
  return (inTokens / 1000) * inn + (outTokens / 1000) * outPrice
})
const estimateLabel = computed(() => {
  if (!model.value) return ''
  if (estimateAmount.value == null) return '未定价'
  return `上限约 ¥${formatMoney(estimateAmount.value)}`
})
const balanceWarn = computed(() => {
  if (!balanceKnown.value || estimateAmount.value == null) return ''
  if (balanceTotal.value + 1e-9 >= estimateAmount.value) return ''
  return '可用余额可能低于预估上限，仍可尝试发送（以网关校验为准）'
})
const paramSummary = computed(() => {
  if (!model.value) return ''
  const bits = [
    model.value,
    `T=${temperature.value}`,
    `max=${Math.max(1, Math.round(Number(maxTokens.value) || 1))}`,
  ]
  if (estimateLabel.value) bits.push(estimateLabel.value)
  return bits.join(' · ')
})
const disclaimer = computed(() => {
  if (mode.value === 'video') return '视频走 POST /v1/videos。当前没有厂商适配时不会转发，也不会按对话接口计费。'
  if (mode.value === 'speech') return '语音合成还没有厂商适配，本次不会转发到对话接口。'
  return '文本对话走 POST /v1/chat/completions，按已发布的 token 价格计费。'
})
const hints = computed(() => {
  if (mode.value === 'video') return ['人物缓缓转头', '树叶在风中摆动', '镜头缓慢推进']
  if (mode.value === 'speech') return ['今天天气不错，适合出门。', '请用平稳的语气读这段话。']
  return quickHints
})

function formatMoney(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return '—'
  return n.toFixed(4).replace(/\.?0+$/, '') || '0'
}

function enterDelay(i) {
  return { animationDelay: `${Math.min(i, 8) * 80}ms` }
}

function onLogScroll() {
  const el = logEl.value
  if (!el) return
  const gap = el.scrollHeight - el.scrollTop - el.clientHeight
  stickToBottom.value = gap < 80
  showJumpLatest.value = gap >= 120
}

function scrollLog(force) {
  nextTick(() => {
    const el = logEl.value
    if (!el) return
    if (force || stickToBottom.value) {
      el.scrollTop = el.scrollHeight
      showJumpLatest.value = false
      stickToBottom.value = true
    } else {
      showJumpLatest.value = true
    }
  })
}

function jumpLatest() {
  stickToBottom.value = true
  scrollLog(true)
}

function pushTurn(turn) {
  const row = { id: crypto.randomUUID(), status: 'done', ...turn }
  turns.value = [...turns.value, row]
  scrollLog()
  return row.id
}

function patchTurn(id, fields) {
  turns.value = turns.value.map((item) => (item.id === id ? { ...item, ...fields } : item))
  scrollLog()
}

function unusable(id) {
  return !!callable.value && !callable.value.has(id)
}

function modelLabel(id) {
  return unusable(id) ? `${id}（当前 Key 不可调用）` : id
}

function readPrefs() {
  try {
    return JSON.parse(localStorage.getItem(prefsKey) || '{}') || {}
  } catch {
    return {}
  }
}

function persistPrefs() {
  const cur = readPrefs()
  const byModel = { ...(cur.byModel || {}) }
  if (model.value) {
    byModel[model.value] = {
      maxTokens: Math.max(1, Math.round(Number(maxTokens.value) || 1)),
      temperature: Number(temperature.value),
      topP: Number(topP.value),
      topK: Math.round(Number(topK.value) || 0),
      frequency: Number(frequency.value) || 0,
      thinking: thinking.value,
      effort: effort.value,
    }
  }
  localStorage.setItem(prefsKey, JSON.stringify({ lastModel: model.value || cur.lastModel || '', byModel }))
}

function applyPrefsFor(id) {
  const row = readPrefs().byModel?.[id]
  if (!row) return
  if (row.maxTokens) maxTokens.value = row.maxTokens
  if (row.temperature != null) temperature.value = row.temperature
  if (row.topP != null) topP.value = row.topP
  if (row.topK != null) topK.value = row.topK
  if (row.frequency != null) frequency.value = row.frequency
  if (row.thinking) thinking.value = row.thinking
  if (row.effort) effort.value = row.effort
}

function onModelChange() {
  applyPrefsFor(model.value)
  persistPrefs()
}

function resetParams() {
  const d = defaultParams()
  maxTokens.value = d.maxTokens
  temperature.value = d.temperature
  topP.value = d.topP
  topK.value = d.topK
  frequency.value = d.frequency
  thinking.value = d.thinking
  effort.value = d.effort
  persistPrefs()
}

function pickModel() {
  const prefs = readPrefs()
  const prefer = String(route.query.model || model.value || prefs.lastModel || '')
  if (prefer && models.value.includes(prefer) && !unusable(prefer)) {
    suppressModelWatch = true
    model.value = prefer
    applyPrefsFor(prefer)
    suppressModelWatch = false
    return
  }
  const next = models.value.find((id) => !unusable(id)) || ''
  suppressModelWatch = true
  model.value = next
  if (next) applyPrefsFor(next)
  suppressModelWatch = false
}

async function loadModels() {
  error.value = ''
  try {
    const want = mode.value === 'chat' ? 'chat' : mode.value
    const rows = await loadMappedModelMeta()
    models.value = rows.filter((row) => (row.modality || 'chat') === want).map((row) => row.id)
  } catch (e) {
    fail(e.message)
    models.value = []
  }
  callable.value = null
  const key = apiKey.value.trim()
  if (key) {
    sessionStorage.setItem('playground_key', key)
    try {
      callable.value = new Set(await loadGatewayModels(key))
    } catch (e) {
      if (!error.value) fail(e.message)
    }
  }
  pickModel()
}

async function loadPrices() {
  try {
    const rows = await loadMappedPrices()
    const map = {}
    for (const row of rows || []) {
      const id = String(row.public_model || '').trim()
      if (!id || row.bill_unit) continue
      if (Number(row.input_price) > 0 || Number(row.output_price) > 0) map[id] = row
    }
    priceByModel.value = map
  } catch {
    priceByModel.value = {}
  }
}

function usableGift(row) {
  if (!row || row.kind !== 'gift' || row.status !== 'active') return 0
  const n = Number(row.remaining)
  if (!Number.isFinite(n) || n <= 0) return 0
  if (row.expire_at) {
    const t = new Date(row.expire_at).getTime()
    if (!Number.isNaN(t) && t <= Date.now()) return 0
  }
  return n
}

async function loadBalance() {
  balanceKnown.value = false
  let total = 0
  let ok = false
  if (hasCap('account.read')) {
    try {
      const data = await api.listAccounts()
      total += (data.items || []).reduce((n, a) => n + (Number(a.spendable) || 0), 0)
      ok = true
    } catch { /* ignore */ }
  }
  if (hasCap('credit.read')) {
    try {
      const data = await api.listCredits()
      total += (data.items || []).reduce((n, row) => n + usableGift(row), 0)
      ok = true
    } catch { /* ignore */ }
  }
  balanceTotal.value = total
  balanceKnown.value = ok
}

function fail(msg) {
  error.value = msg
}

function dismissFeeBanner() {
  showFeeBanner.value = false
  localStorage.setItem(feeDismissKey, '1')
}

function stopWaitClock() {
  waitGen += 1
  if (waitTimer) {
    clearInterval(waitTimer)
    waitTimer = 0
  }
}

function formatElapsed(ms) {
  const sec = Math.max(0, Math.floor(ms / 1000))
  const m = String(Math.floor(sec / 60)).padStart(2, '0')
  const s = String(sec % 60).padStart(2, '0')
  return `${m}:${s}`
}

function startWaitClock(turnID, started) {
  stopWaitClock()
  const gen = waitGen
  patchTurn(turnID, { elapsedMs: 0, waitHint: '' })
  waitTimer = setInterval(() => {
    if (gen !== waitGen) return
    const elapsed = Date.now() - started
    let waitHint = ''
    if (elapsed >= 90000) waitHint = '耗时较长，请不要关闭页面'
    else if (elapsed >= 20000) waitHint = '通常还需要一些时间，请稍候'
    patchTurn(turnID, { elapsedMs: elapsed, waitHint })
  }, 400)
}

function pendingLabel(turn) {
  const clock = formatElapsed(turn.elapsedMs || 0)
  return turn.waitHint ? `回复中 ${clock} · ${turn.waitHint}` : `回复中 ${clock}`
}

function turnMeta(turn) {
  const bits = [turn.model].filter(Boolean)
  if (turn.status === 'done' && turn.elapsedMs != null) bits.push(`用时 ${(turn.elapsedMs / 1000).toFixed(1)}s`)
  return bits.join(' · ')
}

function historyMessages(excludePending = true) {
  return turns.value
    .filter((turn) => {
      if (turn.role !== 'user' && turn.role !== 'assistant') return false
      if (excludePending && turn.status === 'pending') return false
      if (turn.status === 'error') return false
      if (turn.role === 'assistant' && !String(turn.text || '').trim()) return false
      return true
    })
    .map((turn) => ({ role: turn.role, content: turn.text || '' }))
}

function bodyFor(target, msgs) {
  return {
    model: target,
    messages: msgs,
    temperature: Number(temperature.value),
    top_p: Number(topP.value),
    max_tokens: Math.max(1, Math.round(Number(maxTokens.value) || 1)),
    top_k: Math.round(Number(topK.value) || 0),
    frequency_penalty: Number(frequency.value) || 0,
    enable_thinking: thinking.value === 'on',
    reasoning_effort: effort.value,
  }
}

function referenceList() {
  return referenceText.value.split(/\s+/).map((item) => item.trim()).filter(Boolean)
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

async function send(opts = {}) {
  if (mode.value !== 'chat') return sendMedia()
  const key = apiKey.value.trim()
  if (!key) return fail('请填写 API Key')
  const askedModel = opts.model || model.value
  if (!askedModel) return fail('请选择模型。')
  if (unusable(askedModel)) return fail('当前 Key 不能调用这个模型。')
  const asked = opts.prompt != null ? opts.prompt : prompt.value
  if (!String(asked).trim()) return fail('请输入消息')

  if (balanceKnown.value && estimateAmount.value != null && balanceTotal.value < estimateAmount.value) {
    const ok = await askConfirm({
      level: 'caution',
      title: '余额可能不足',
      message: '可用余额可能低于本次预估上限，仍要继续发送吗？',
      impact: [`本次预估上限约 ¥${formatMoney(estimateAmount.value)}`, `当前可用约 ¥${formatMoney(balanceTotal.value)}`],
      confirmText: '仍要发送',
    })
    if (!ok) return
  }

  loading.value = true
  error.value = ''
  composerNote.value = ''
  stickToBottom.value = true

  if (!opts.skipUserBubble) {
    pushTurn({ role: 'user', kind: 'text', text: asked })
  }

  const started = Date.now()
  const turnID = pushTurn({
    role: 'assistant',
    kind: 'text',
    status: 'pending',
    model: askedModel,
    prompt: asked,
    text: '',
    startedAt: started,
    elapsedMs: 0,
  })

  const msgs = historyMessages(true)
  // pending 助手回合尚未写入；用户回合已在 turns 中
  abortCtrl = new AbortController()
  startWaitClock(turnID, started)
  try {
    const res = await callChat({ apiKey: key, signal: abortCtrl.signal, body: bodyFor(askedModel, msgs) })
    if (!res.ok) {
      const msg = `请求失败：${explainGatewayError(res.data, res.raw)}`
      stopWaitClock()
      patchTurn(turnID, { status: 'error', errorText: msg, elapsedMs: Date.now() - started })
      fail(msg)
      schedulePersistConversation()
      return
    }
    const text = assistantText(res.data) || res.raw || '（空响应）'
    let compareText = ''
    if (compare.value && compareModel.value && compareModel.value !== askedModel) {
      if (unusable(compareModel.value)) {
        compareText = '当前 Key 不能调用对比模型。'
      } else {
        const other = await callChat({ apiKey: key, signal: abortCtrl.signal, body: bodyFor(compareModel.value, msgs) })
        compareText = other.ok ? (assistantText(other.data) || '（空响应）') : explainGatewayError(other.data, other.raw)
      }
    }
    if (!opts.keepPrompt) prompt.value = ''
    replaying.value = false
    error.value = ''
    stopWaitClock()
    patchTurn(turnID, {
      status: 'done',
      text,
      compareText,
      compareModel: compareModel.value,
      elapsedMs: Date.now() - started,
      waitHint: '',
    })
    loadBalance()
    schedulePersistConversation()
  } catch (e) {
    stopWaitClock()
    const msg = e?.name === 'AbortError'
      ? '已停止等待。若上游已经受理，本次仍可能计费'
      : `请求失败：${e.message || '请求失败'}`
    patchTurn(turnID, { status: 'error', errorText: msg, elapsedMs: Date.now() - started })
    fail(msg)
    schedulePersistConversation()
  } finally {
    stopWaitClock()
    loading.value = false
    abortCtrl = null
  }
}

async function sendMedia() {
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
  const asked = prompt.value
  messages.value = [...messages.value, { role: 'user', text: asked }]
  try {
    if (mode.value === 'video') {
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
    } else {
      const res = await callSpeech({
        apiKey: key,
        body: { model: model.value, input: prompt.value, voice: voice.value, speed: Number(speed.value) },
      })
      if (!res.ok) {
        error.value = explainGatewayError(res.data, res.raw)
        return
      }
      messages.value = [...messages.value, { role: 'assistant', text: '已收到语音结果' }]
    }
    prompt.value = ''
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

function stopWait() {
  abortCtrl?.abort()
}

function retryTurn(turn) {
  if (loading.value) return
  const idx = turns.value.findIndex((item) => item.id === turn.id)
  if (idx >= 0) {
    const next = [...turns.value]
    next.splice(idx, 1)
    if (idx > 0 && next[idx - 1]?.role === 'user' && next[idx - 1]?.text === turn.prompt) {
      next.splice(idx - 1, 1)
    }
    turns.value = next
  }
  send({ prompt: turn.prompt, model: turn.model })
}

function replayTurn(turn) {
  prompt.value = turn.prompt || ''
  if (turn.model && models.value.includes(turn.model)) model.value = turn.model
  replaying.value = true
  nextTick(() => promptEl.value?.focus())
}

async function copyTurn(turn) {
  try {
    await navigator.clipboard.writeText(turn.text || '')
    composerNote.value = '已复制回复'
  } catch {
    fail('复制失败')
  }
}

function removeTurn(turn) {
  const idx = turns.value.findIndex((item) => item.id === turn.id)
  if (idx < 0) return
  const next = [...turns.value]
  next.splice(idx, 1)
  if (idx > 0 && next[idx - 1]?.role === 'user' && next[idx - 1]?.text === turn.prompt) {
    next.splice(idx - 1, 1)
  }
  turns.value = next
  schedulePersistConversation()
}

function onPromptKey(ev) {
  if ((ev.ctrlKey || ev.metaKey) && ev.key === 'Enter') {
    ev.preventDefault()
    if (!sendDisabled.value) send()
  }
}

function applyInspire(card) {
  prompt.value = card.prompt
  replaying.value = false
  nextTick(() => promptEl.value?.focus())
}

function relativeTime(raw) {
  const t = Date.parse(raw)
  if (!Number.isFinite(t)) return ''
  const diff = Math.max(0, Date.now() - t)
  if (diff < 60000) return '刚刚'
  if (diff < 3600000) return `${Math.floor(diff / 60000)} 分钟前`
  if (diff < 86400000) return `${Math.floor(diff / 3600000)} 小时前`
  if (diff < 86400000 * 7) return `${Math.floor(diff / 86400000)} 天前`
  return new Date(t).toLocaleString()
}

function currentSettings() {
  return {
    studio: 'chat',
    model: model.value || '',
    maxTokens: Math.max(1, Math.round(Number(maxTokens.value) || 1)),
    temperature: Number(temperature.value),
    topP: Number(topP.value),
    topK: Math.round(Number(topK.value) || 0),
    frequency: Number(frequency.value) || 0,
    thinking: thinking.value,
    effort: effort.value,
  }
}

function applySettings(settings) {
  if (!settings || typeof settings !== 'object') return
  if (settings.model && models.value.includes(settings.model)) {
    suppressModelWatch = true
    model.value = settings.model
    suppressModelWatch = false
  }
  if (settings.maxTokens) maxTokens.value = settings.maxTokens
  if (settings.temperature != null) temperature.value = settings.temperature
  if (settings.topP != null) topP.value = settings.topP
  if (settings.topK != null) topK.value = settings.topK
  if (settings.frequency != null) frequency.value = settings.frequency
  if (settings.thinking) thinking.value = settings.thinking
  if (settings.effort) effort.value = settings.effort
}

function serializeTurns() {
  return turns.value
    .filter((turn) => turn.status !== 'pending')
    .map((turn) => ({
      id: turn.id,
      role: turn.role,
      kind: turn.kind || 'text',
      text: turn.text,
      status: turn.status || 'done',
      model: turn.model,
      prompt: turn.prompt,
      errorText: turn.errorText,
      elapsedMs: turn.elapsedMs,
      compareText: turn.compareText,
      compareModel: turn.compareModel,
    }))
}

function hydrateTurns(rows) {
  return (Array.isArray(rows) ? rows : []).map((turn) => ({ ...turn }))
}

function isImageConversationPayload(data) {
  if (!data || typeof data !== 'object') return false
  if (String(data.settings?.studio || '').toLowerCase() === 'image') return true
  const turns = Array.isArray(data.turns) ? data.turns : []
  return turns.some((turn) => {
    if (String(turn?.kind || '').toLowerCase() === 'images') return true
    return Array.isArray(turn?.images) && turn.images.length > 0
  })
}

function conversationTitleFromTurns(rows) {
  const first = (rows || []).find((turn) => turn.role === 'user' && String(turn.text || '').trim())
  const text = String(first?.text || '').trim().replace(/\s+/g, ' ')
  if (!text) return '新对话'
  const chars = [...text]
  return chars.length > 20 ? `${chars.slice(0, 20).join('')}…` : text
}

function upsertConversationListItem(row) {
  if (!row?.id) return
  const next = {
    id: row.id,
    title: row.title || '新对话',
    created_at: row.created_at,
    updated_at: row.updated_at || row.created_at,
  }
  conversations.value = [next, ...conversations.value.filter((item) => item.id !== row.id)]
}

async function persistConversation(opts = {}) {
  const id = activeConversationId.value
  if (!id || conversationBusy.value) return
  // 绝不把图像回合写进文本会话，也不要用 chat settings 去覆盖图像会话
  if (turns.value.some((turn) => String(turn?.kind || '').toLowerCase() === 'images' || (turn?.images?.length > 0))) {
    return
  }
  const turnsPayload = serializeTurns()
  const title = opts.title || conversationTitleFromTurns(turnsPayload)
  try {
    const data = await api.updateStudioConversation(id, {
      title,
      turns: turnsPayload,
      settings: currentSettings(),
    })
    upsertConversationListItem(data)
  } catch (e) {
    if (!opts.silent) fail(e.message || '对话保存失败')
  }
}

function schedulePersistConversation() {
  if (persistTimer) clearTimeout(persistTimer)
  persistTimer = setTimeout(() => {
    persistTimer = 0
    persistConversation({ silent: true })
  }, 400)
}

async function loadConversations() {
  conversationNote.value = ''
  try {
    const data = await api.listStudioConversations({ studio: 'chat' })
    conversations.value = data?.data || []
  } catch {
    conversationNote.value = '对话列表暂时无法加载'
    conversations.value = []
  }
}

async function createConversationRecord(seed = {}) {
  const data = await api.createStudioConversation({
    title: seed.title || '新对话',
    turns: seed.turns || [],
    settings: seed.settings || currentSettings(),
  })
  upsertConversationListItem(data)
  return data
}

async function ensureActiveConversation() {
  if (activeConversationId.value) return
  while (conversations.value.length) {
    const first = conversations.value[0]
    const ok = await selectConversation(first.id, { skipSave: true })
    if (ok) return
    conversations.value = conversations.value.filter((row) => row.id !== first.id)
  }
  const created = await createConversationRecord()
  activeConversationId.value = created.id
  turns.value = hydrateTurns(created.turns || [])
}

async function createNewConversation() {
  if (loading.value || conversationBusy.value) return
  conversationBusy.value = true
  try {
    if (activeConversationId.value) await persistConversation({ silent: true })
    const created = await createConversationRecord()
    activeConversationId.value = created.id
    turns.value = []
    replaying.value = false
    stickToBottom.value = true
    showJumpLatest.value = false
    error.value = ''
    composerNote.value = ''
  } catch (e) {
    fail(e.message || '无法创建对话')
  } finally {
    conversationBusy.value = false
  }
}

async function selectConversation(id, opts = {}) {
  if (!id || id === activeConversationId.value) return true
  if (loading.value) {
    fail('回复进行中，请先停止或等待完成')
    return false
  }
  conversationBusy.value = true
  try {
    if (!opts.skipSave && activeConversationId.value) await persistConversation({ silent: true })
    const data = await api.getStudioConversation(id, { studio: 'chat' })
    if (isImageConversationPayload(data)) {
      conversations.value = conversations.value.filter((row) => row.id !== id)
      fail('该会话属于图像生成，已从文本对话中移除')
      return false
    }
    activeConversationId.value = data.id
    turns.value = hydrateTurns(data.turns || [])
    applySettings(data.settings)
    replaying.value = false
    stickToBottom.value = true
    scrollLog(true)
    error.value = ''
    composerNote.value = ''
    upsertConversationListItem(data)
    return true
  } catch (e) {
    conversations.value = conversations.value.filter((row) => row.id !== id)
    fail(e.message || '无法打开对话')
    return false
  } finally {
    conversationBusy.value = false
  }
}

async function renameConversation(item) {
  if (!item?.id) return
  const next = await askText({
    title: '重命名对话',
    label: '对话名称',
    initial: item.title || '新对话',
    required: false,
    maxLength: 60,
  })
  if (next === null) return
  const title = next || '新对话'
  conversationBusy.value = true
  try {
    if (item.id === activeConversationId.value) {
      await persistConversation({ title, silent: false })
    } else {
      const data = await api.updateStudioConversation(item.id, { title })
      upsertConversationListItem(data)
    }
  } catch (e) {
    toast.error(e, '改名失败')
  } finally {
    conversationBusy.value = false
  }
}

async function deleteConversation(item) {
  if (!item?.id) return
  const title = item.title || '新对话'
  const ok = await askConfirm({
    level: 'caution',
    title: '删除对话',
    message: `删除对话「${title}」。`,
    impact: ['对话里的全部消息一并删除', '不能撤销'],
    confirmText: '确认删除',
  })
  if (!ok) return
  conversationBusy.value = true
  try {
    await api.deleteStudioConversation(item.id)
    conversations.value = conversations.value.filter((row) => row.id !== item.id)
    if (activeConversationId.value === item.id) {
      activeConversationId.value = ''
      turns.value = []
      if (conversations.value.length) await selectConversation(conversations.value[0].id, { skipSave: true })
      else await ensureActiveConversation()
    }
  } catch (e) {
    toast.error(e, '删除失败')
  } finally {
    conversationBusy.value = false
  }
}

watch(model, () => {
  if (suppressModelWatch || mode.value !== 'chat') return
  applyPrefsFor(model.value)
  persistPrefs()
})

onMounted(async () => {
  apiKey.value = sessionStorage.getItem('playground_key') || ''
  if (route.query.model) model.value = String(route.query.model)
  loadModels()
  if (mode.value === 'chat') {
    loadPrices()
    loadBalance()
    await loadConversations()
    try {
      await ensureActiveConversation()
    } catch (e) {
      conversationNote.value = e.message || '无法初始化对话'
    }
  }
})

onBeforeUnmount(() => {
  stopWaitClock()
  abortCtrl?.abort()
  if (persistTimer) clearTimeout(persistTimer)
  if (mode.value === 'chat' && activeConversationId.value) persistConversation({ silent: true })
})
</script>
