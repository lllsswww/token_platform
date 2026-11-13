<template>
  <div class="image-studio-page" @paste="onPaste">
    <p v-if="showFeeBanner" class="fee-banner image-studio-fee">
      <span>在线体验会对调用产生费用。<router-link to="/models">查看模型</router-link></span>
      <button type="button" class="image-studio-fee-close" aria-label="关闭费用提示" @click="dismissFeeBanner">×</button>
    </p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div class="image-studio">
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
          <p v-if="unitPrice == null && model" class="muted tiny">当前模型未找到按张定价，生成时可能返回未定价。</p>
        </div>
        <div class="param-row">
          <label>API Key</label>
          <div class="image-studio-key">
            <input v-model="apiKey" :type="showKey ? 'text' : 'password'" autocomplete="off" placeholder="sk-…" @change="loadModels" />
            <button type="button" class="pwd-toggle" :aria-label="showKey ? '隐藏 Key' : '显示 Key'" :aria-pressed="showKey" @click="showKey = !showKey">{{ showKey ? '隐' : '显' }}</button>
          </div>
        </div>
        <div class="param-row">
          <label>比例</label>
          <div class="ratio-row image-studio-ratios">
            <button v-for="ratio in ratios" :key="ratio" type="button" :class="{ on: imageSize === ratio }" @click="setSize(ratio)">
              <i class="image-studio-shape" :style="ratioBox(ratio)"></i>
              <span>{{ ratio }}</span>
            </button>
          </div>
        </div>
        <div class="param-row">
          <label>张数</label>
          <input v-model.number="imageCount" type="number" min="1" max="15" step="1" @change="persistPrefs" />
          <button class="btn link" type="button" @click="resetParams">重置参数</button>
        </div>
        <div class="param-row">
          <label>参考图</label>
          <label class="image-studio-drop" :class="{ over: dragOver }" @dragenter.prevent="dragOver = true" @dragover.prevent="dragOver = true" @dragleave.prevent="dragOver = false" @drop.prevent="onDrop">
            拖拽、点击选择，或在页面内 Ctrl+V / ⌘V 粘贴
            <input class="image-studio-file" type="file" accept="image/jpeg,image/png" multiple @change="onPick" />
          </label>
          <div v-if="localRefs.length" class="image-studio-thumbs">
            <div v-for="item in localRefs" :key="item.localID" class="image-studio-thumb" :class="item.status">
              <img :src="item.preview" alt="" />
              <button v-if="item.status === 'error'" type="button" @click="retryRef(item)">重试</button>
              <button v-else type="button" @click="removeRef(item)">移除</button>
            </div>
          </div>
          <button class="btn link image-studio-url-toggle" type="button" @click="urlPanelOpen = !urlPanelOpen">{{ urlPanelOpen ? '收起链接' : '粘贴链接' }}</button>
          <textarea v-if="urlPanelOpen" v-model="referenceText" placeholder="每行一个 http 或 https 地址"></textarea>
          <p v-if="refCount >= 6" class="muted tiny">超过 6 张时参考效果可能下降</p>
        </div>
      </aside>

      <section class="image-studio-stage">
        <div v-if="paramSummary" class="image-studio-summary" aria-live="polite">{{ paramSummary }}</div>
        <div ref="logEl" class="image-studio-log" @scroll="onLogScroll">
          <div v-if="!turns.length" class="image-studio-empty">
            <p class="image-studio-empty-title">试试这些灵感</p>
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
            <div v-else-if="turn.kind === 'images'" class="image-studio-bubble bot image-studio-reply" :style="enterDelay(ti)">
              <div class="image-studio-meta">
                <span>{{ turnMeta(turn) }}</span>
                <span v-if="turn.status === 'done'" class="image-studio-save-tag" :class="{ warn: turn.savedCount < (turn.images?.length || 0) }">{{ saveLabel(turn) }}</span>
              </div>

              <div v-if="turn.status === 'pending'" class="image-studio-pending">
                <div class="image-studio-skeleton" :style="{ aspectRatio: ratioCss(turn.size || imageSize) }"></div>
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
                <div class="image-studio-status-row">
                  <span class="muted tiny">{{ turn.images?.length || 0 }} 张结果</span>
                  <button v-if="(turn.images?.length || 0) > 1" class="btn secondary" type="button" @click="downloadEvery(turn)">下载全部</button>
                </div>
                <div class="image-studio-grid" :class="gridClass(turn.images.length)">
                  <div
                    v-for="(item, ii) in turn.images"
                    :key="item.key"
                    class="image-studio-cell"
                    :style="{ animationDelay: `${ii * 80}ms` }"
                    @click="openPreview(turn, ii)"
                  >
                    <img
                      :src="item.src"
                      alt="生成结果"
                      :class="{ ready: item.ready }"
                      @load="markReady(item)"
                      @error="useUpstream(item)"
                    />
                    <button class="btn secondary" type="button" aria-label="下载图片" @click.stop="downloadOne(item)">下载</button>
                  </div>
                </div>
                <div class="image-studio-actions">
                  <button class="btn secondary" type="button" @click="downloadEvery(turn)">下载</button>
                  <button class="btn secondary" type="button" @click="openPreview(turn, 0)">放大</button>
                  <button class="btn secondary" type="button" @click="useAsReference(turn.images[0])">作参考图</button>
                  <button class="btn secondary" type="button" @click="replayParams(turn)">同参数再生成</button>
                  <button class="btn secondary" type="button" @click="removeTurn(turn)">移除</button>
                </div>
              </template>
            </div>
          </template>
        </div>
        <button v-if="showJumpLatest" class="image-studio-jump" type="button" @click="jumpLatest">↓ 回到最新</button>

        <div class="image-studio-styles">
          <button v-for="style in styleChips" :key="style.label" type="button" class="chip" @click="appendStyle(style.phrase)">{{ style.label }}</button>
        </div>
        <form class="image-studio-form" @submit.prevent="send()">
          <textarea ref="promptEl" v-model="prompt" placeholder="输入提示词…" @keydown="onPromptKey"></textarea>
          <p class="image-studio-count">已输入 {{ promptCount }} / 800</p>
          <p v-if="promptCount > 800" class="image-studio-hint">提示词不超过 800 个字符</p>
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
          <p>图像走 POST /v1/images/generations，按生成张数计费。需要已发布的按张价格。</p>
        </details>
      </section>

      <aside class="image-studio-history">
        <p class="image-studio-history-title">历史生成记录</p>
        <input v-model="historyQuery" class="image-studio-history-search" type="search" placeholder="搜索提示词" aria-label="搜索历史提示词" />
        <p v-if="historyNote" class="muted tiny">{{ historyNote }}</p>
        <div class="image-studio-strip">
          <div
            v-for="item in filteredHistory"
            :key="item.id"
            class="image-studio-card-wrap"
            :class="{ on: activeHistoryId === item.id, pending: item.pending }"
          >
            <button type="button" class="image-studio-card" :class="{ on: activeHistoryId === item.id }" @click="openHistory(item)">
              <span v-if="item.pending" class="image-studio-card-spin" aria-hidden="true"></span>
              <img v-else-if="item.cover" :src="item.cover" alt="" loading="lazy" />
              <span class="image-studio-card-body">
                <span>{{ item.prompt || '（无提示词）' }}</span>
                <span v-if="item.created_at" class="muted tiny">{{ relativeTime(item.created_at) }}</span>
              </span>
            </button>
            <div v-if="!item.pending" class="image-studio-card-actions">
              <button type="button" aria-label="复制提示词" @click.stop="copyPrompt(item)">复制</button>
              <button type="button" aria-label="填入再生成" @click.stop="fillFromHistory(item)">填入</button>
              <button type="button" aria-label="加入当前对话" @click.stop="joinHistoryToChat(item)">加入对话</button>
              <button v-if="item.cover" type="button" aria-label="下载封面" @click.stop="downloadCover(item)">下载</button>
            </div>
          </div>
        </div>
        <button v-if="historyHasMore" class="btn secondary image-studio-history-more" type="button" :disabled="historyLoading" @click="loadMoreHistory">
          {{ historyLoading ? '加载中…' : '加载更多' }}
        </button>
      </aside>
    </div>

    <div v-if="preview" class="image-studio-mask" role="dialog" aria-modal="true" aria-label="图片预览" @click.self="closePreview">
      <button type="button" class="image-studio-mask-nav prev" aria-label="上一张" :disabled="!previewHasPrev" @click="previewStep(-1)">‹</button>
      <img :src="preview.src" alt="原图" />
      <button type="button" class="image-studio-mask-nav next" aria-label="下一张" :disabled="!previewHasNext" @click="previewStep(1)">›</button>
      <button type="button" class="image-studio-mask-close" aria-label="关闭预览" @click="closePreview">×</button>
    </div>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api'
import { hasCap } from '../auth'
import { loadMappedModelMeta, loadMappedPrices } from '../mapped-models'
import { loadGatewayModels, callImages, explainGatewayError, runeCount, imageRequestBody, downloadURL, downloadAllImages } from '../studio-call'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask: askConfirm, askText } = useConfirm()
const toast = useToast()

const ratios = ['1:1', '3:2', '4:3', '16:9', '9:16', '3:4', '21:9']
const maxBytes = 30 * 1024 * 1024
const oneBytes = 15 * 1024 * 1024
const prefsKey = 'studio_image_prefs'
const feeDismissKey = 'studio_fee_banner_dismissed'
const inspireCards = [
  { title: '夏日街景', prompt: '夏天午后的城市街角，阳光透过树叶，胶片感，写实', color: '#f6d9a8' },
  { title: '水墨山水', prompt: '远山薄雾，一叶扁舟，中国水墨画风格，留白', color: '#d9e2ec' },
  { title: '赛博夜市', prompt: '霓虹灯夜市，雨后地面反光，赛博朋克，电影构图', color: '#d4c4ff' },
  { title: '产品静物', prompt: '极简白色背景上的陶瓷杯，柔光，商业摄影', color: '#e8e6e1' },
  { title: '动漫角色', prompt: '少年站在天台看晚霞，日系动漫风格，高清', color: '#f5c6d0' },
  { title: '3D 小景', prompt: '等距视角的微型书房，柔和光照，3D 渲染', color: '#c9e7d8' },
]
const styleChips = [
  { label: '写实', phrase: '，写实摄影风格' },
  { label: '动漫', phrase: '，日系动漫风格' },
  { label: '国风水墨', phrase: '，中国水墨画风格' },
  { label: '3D', phrase: '，精致 3D 渲染' },
]

const route = useRoute()
const apiKey = ref('')
const showKey = ref(false)
const models = ref([])
const callable = ref(null)
const model = ref('')
const imageSize = ref('3:2')
const imageCount = ref(1)
const referenceText = ref('')
const urlPanelOpen = ref(false)
const localRefs = ref([])
const prompt = ref('')
const promptEl = ref(null)
const loading = ref(false)
const error = ref('')
const composerNote = ref('')
const turns = ref([])
const logEl = ref(null)
const stickToBottom = ref(true)
const showJumpLatest = ref(false)
const history = ref([])
const historyNote = ref('')
const historyQuery = ref('')
const historyHasMore = ref(false)
const historyLoading = ref(false)
const activeHistoryId = ref('')
const preview = ref(null)
const dragOver = ref(false)
const replaying = ref(false)
const showFeeBanner = ref(localStorage.getItem(feeDismissKey) !== '1')
const priceByModel = ref({})
const balanceTotal = ref(0)
const balanceKnown = ref(false)
const canRecharge = computed(() => hasCap('recharge.read'))
const conversations = ref([])
const activeConversationId = ref('')
const conversationNote = ref('')
const conversationBusy = ref(false)
let abortCtrl = null
let waitTimer = 0
let waitGen = 0
let suppressModelWatch = false
let persistTimer = 0

const promptCount = computed(() => runeCount(prompt.value))
const uploading = computed(() => localRefs.value.some((item) => item.status === 'uploading'))
const refCount = computed(() => readyRefs().length + urlList().length)
const sendDisabled = computed(() => loading.value || uploading.value || !model.value || promptCount.value > 800)
const sendLabel = computed(() => (replaying.value ? '再次生成' : '生成'))
const unitPrice = computed(() => {
  const row = priceByModel.value[model.value]
  if (!row) return null
  const n = Number(row.unit_price)
  return Number.isFinite(n) && n > 0 ? n : null
})
const estimateAmount = computed(() => {
  if (unitPrice.value == null) return null
  const n = Math.min(15, Math.max(1, Math.round(Number(imageCount.value) || 1)))
  return unitPrice.value * n
})
const estimateLabel = computed(() => {
  if (!model.value) return ''
  if (unitPrice.value == null) return '未定价'
  return `约 ¥${formatMoney(estimateAmount.value)}`
})
const balanceWarn = computed(() => {
  if (!balanceKnown.value || estimateAmount.value == null) return ''
  if (balanceTotal.value + 1e-9 >= estimateAmount.value) return ''
  return '可用余额可能低于预估费用，仍可尝试生成（以网关校验为准）'
})
const paramSummary = computed(() => {
  if (!model.value) return ''
  const bits = [model.value, imageSize.value, `${Math.min(15, Math.max(1, Math.round(Number(imageCount.value) || 1)))}张`]
  if (estimateLabel.value) bits.push(estimateLabel.value)
  return bits.join(' · ')
})
const keyChip = computed(() => {
  if (!apiKey.value.trim() || !callable.value) return ''
  return `可调用 ${[...callable.value].filter((id) => models.value.includes(id)).length} 个图像模型`
})
const filteredHistory = computed(() => {
  const q = historyQuery.value.trim().toLowerCase()
  if (!q) return history.value
  return history.value.filter((item) => String(item.prompt || '').toLowerCase().includes(q))
})
const previewHasPrev = computed(() => preview.value && preview.value.index > 0)
const previewHasNext = computed(() => {
  if (!preview.value) return false
  return preview.value.index < (preview.value.images?.length || 0) - 1
})

function formatMoney(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return '—'
  return n.toFixed(4).replace(/\.?0+$/, '') || '0'
}

function gridClass(n) {
  if (n <= 1) return 'cols-1'
  if (n <= 4) return 'cols-2'
  return 'cols-3'
}

function ratioCss(ratio) {
  const [w, h] = String(ratio || '3:2').split(':').map(Number)
  if (!w || !h) return '3 / 2'
  return `${w} / ${h}`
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
  const row = { id: crypto.randomUUID(), images: [], status: 'done', ...turn }
  turns.value = [...turns.value, row]
  scrollLog()
  return row.id
}

function patchTurn(id, fields) {
  const row = turns.value.find((item) => item.id === id)
  if (!row) return
  turns.value = turns.value.map((item) => (item.id === id ? { ...item, ...fields } : item))
  scrollLog()
}

function ratioBox(ratio) {
  const [w, h] = ratio.split(':').map(Number)
  const height = 14
  const width = Math.max(6, Math.min(28, Math.round(height * w / h)))
  return { width: `${width}px`, height: `${height}px` }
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
      size: imageSize.value,
      n: Math.min(15, Math.max(1, Math.round(Number(imageCount.value) || 1))),
    }
  }
  localStorage.setItem(prefsKey, JSON.stringify({ lastModel: model.value || cur.lastModel || '', byModel }))
}

function applyPrefsFor(id) {
  const cur = readPrefs()
  const row = cur.byModel?.[id]
  if (!row) return
  if (ratios.includes(row.size)) imageSize.value = row.size
  if (row.n) imageCount.value = row.n
}

function setSize(ratio) {
  imageSize.value = ratio
  persistPrefs()
}

function resetParams() {
  imageSize.value = '3:2'
  imageCount.value = 1
  persistPrefs()
}

function onModelChange() {
  applyPrefsFor(model.value)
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
    const rows = await loadMappedModelMeta()
    models.value = rows.filter((row) => (row.modality || 'chat') === 'image').map((row) => row.id)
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
      if (!id) continue
      if (String(row.bill_unit || '') === 'image' && Number(row.unit_price) > 0) map[id] = row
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

function urlList() {
  return referenceText.value.split(/\n/).map((item) => item.trim()).filter(Boolean)
}

function readyRefs() {
  return localRefs.value.filter((item) => item.status === 'ok' || item.status === 'uploading')
}

function fail(msg) {
  error.value = msg
}

function dismissFeeBanner() {
  showFeeBanner.value = false
  localStorage.setItem(feeDismissKey, '1')
}

function knownUploadMessage(err) {
  const msg = String(err?.message || '')
  const known = [
    '未使用的参考图过多，请先移除一些或先生成',
    '单张参考图不能超过 15 MB',
    '参考图仅支持 JPEG、PNG',
    '参考图合计不能超过 30 MB',
    '参考图最多 10 张',
  ]
  return known.includes(msg) ? msg : '这张参考图上传失败，请重试'
}

async function looksLikeImage(file) {
  const buf = new Uint8Array(await file.slice(0, 12).arrayBuffer())
  const jpeg = buf[0] === 0xff && buf[1] === 0xd8 && buf[2] === 0xff
  const png = buf[0] === 0x89 && buf[1] === 0x50 && buf[2] === 0x4e && buf[3] === 0x47
  if (jpeg || png) return true
  return file.type === 'image/jpeg' || file.type === 'image/png'
}

async function validateFile(file) {
  if (!(await looksLikeImage(file))) return '参考图仅支持 JPEG、PNG'
  if (file.size > oneBytes) return '单张参考图不能超过 15 MB'
  if (readyRefs().length + urlList().length + 1 > 10) return '参考图最多 10 张'
  const total = readyRefs().reduce((sum, item) => sum + (item.size || 0), 0) + file.size
  if (total > maxBytes) return '参考图合计不能超过 30 MB'
  return ''
}

function patchRef(localID, fields) {
  localRefs.value = localRefs.value.map((item) => (item.localID === localID ? { ...item, ...fields } : item))
}

async function uploadRef(item) {
  composerNote.value = '参考图上传中'
  patchRef(item.localID, { status: 'uploading' })
  try {
    const data = await api.uploadStudioReference(item.file)
    if (item.preview && item.preview.startsWith('blob:')) URL.revokeObjectURL(item.preview)
    patchRef(item.localID, { id: data.id, status: 'ok', preview: api.studioReferenceURL(data.id) })
    if (!localRefs.value.some((row) => row.status === 'uploading') && composerNote.value === '参考图上传中') composerNote.value = ''
  } catch (e) {
    patchRef(item.localID, { status: 'error' })
    if (!localRefs.value.some((row) => row.status === 'uploading') && composerNote.value === '参考图上传中') composerNote.value = ''
    fail(knownUploadMessage(e))
  }
}

async function addFiles(list) {
  const incoming = [...(list || [])]
  for (const file of incoming) {
    const problem = await validateFile(file)
    if (problem) {
      fail(problem)
      if (problem === '参考图最多 10 张' || problem === '参考图合计不能超过 30 MB') break
      continue
    }
    const item = {
      localID: crypto.randomUUID(),
      id: '',
      name: file.name,
      size: file.size,
      status: 'uploading',
      preview: URL.createObjectURL(file),
      file,
    }
    localRefs.value = [...localRefs.value, item]
    await uploadRef(item)
  }
}

function onDrop(ev) {
  dragOver.value = false
  addFiles(ev.dataTransfer?.files || [])
}

function onPick(ev) {
  addFiles(ev.target.files || [])
  ev.target.value = ''
}

async function onPaste(ev) {
  const items = ev.clipboardData?.items
  if (!items?.length) return
  const files = []
  for (const item of items) {
    if (item.kind === 'file' && /^image\//.test(item.type)) {
      const file = item.getAsFile()
      if (file) files.push(file)
    }
  }
  if (!files.length) return
  ev.preventDefault()
  await addFiles(files)
}

async function removeRef(item) {
  if (item.id && item.status === 'ok') {
    try {
      await api.deleteStudioReference(item.id)
    } catch (e) {
      fail(e.message || '这张参考图上传失败，请重试')
      return
    }
  }
  if (item.preview && String(item.preview).startsWith('blob:')) URL.revokeObjectURL(item.preview)
  localRefs.value = localRefs.value.filter((row) => row.localID !== item.localID)
}

function retryRef(item) {
  if (!item.file || item.status === 'uploading') return
  uploadRef(item)
}

function validateURLs(urls) {
  for (const url of urls) {
    if (/^data:/i.test(url)) return '参考图需要公网可访问的 URL'
    if (!/^https?:\/\//i.test(url)) return '参考图需要 http 或 https URL'
  }
  return ''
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
  return turn.waitHint ? `生成中 ${clock} · ${turn.waitHint}` : `生成中 ${clock}`
}

function turnMeta(turn) {
  const bits = [turn.model, turn.size, turn.n ? `${turn.n}张` : ''].filter(Boolean)
  if (turn.status === 'done' && turn.elapsedMs != null) bits.push(`用时 ${(turn.elapsedMs / 1000).toFixed(1)}s`)
  return bits.join(' · ')
}

function saveLabel(turn) {
  const n = turn.images?.length || 0
  const m = turn.savedCount || 0
  if (m === n && m > 0) return '已入历史'
  if (m > 0) return `${m}/${n} 已保存，其余请先下载`
  return '未保存请下载'
}

function resultItem(fields) {
  return {
    key: `${fields.taskID || 'now'}-${fields.index}-${fields.saved ? 's' : 'u'}`,
    index: fields.index,
    src: fields.src,
    downloadUrl: fields.downloadUrl || fields.src,
    upstream: fields.upstream || '',
    saved: !!fields.saved,
    taskID: fields.taskID || '',
    filename: fields.filename || `image-${fields.index}`,
    ready: false,
  }
}

function markReady(item) {
  item.ready = true
}

function useUpstream(item) {
  if (item.upstream && item.src !== item.upstream) {
    item.src = item.upstream
    item.ready = false
  }
}

async function probeSaved(taskID, index) {
  try {
    const res = await fetch(api.studioImageFileURL(taskID, index), { credentials: 'include' })
    return res.ok
  } catch {
    return false
  }
}

function removeLocalHistory(localID) {
  history.value = history.value.filter((item) => item.id !== localID)
}

async function presentResult(data, asked, size, n, localHistoryID) {
  const urls = (data?.data || []).map((item) => item?.url).filter(Boolean)
  const taskID = data?.task_id || ''
  const items = []
  if (!taskID) {
    urls.forEach((url, index) => items.push(resultItem({ index, src: url, saved: false })))
  } else if (data.history_saved) {
    urls.forEach((url, index) => items.push(resultItem({
      index,
      src: api.studioImageFileURL(taskID, index),
      downloadUrl: api.studioImageFileURL(taskID, index, true),
      upstream: url,
      saved: true,
      taskID,
      filename: `image-${taskID}-${index}`,
    })))
  } else {
    for (let index = 0; index < urls.length; index += 1) {
      const ok = await probeSaved(taskID, index)
      if (ok) {
        items.push(resultItem({
          index,
          src: api.studioImageFileURL(taskID, index),
          downloadUrl: api.studioImageFileURL(taskID, index, true),
          upstream: urls[index],
          saved: true,
          taskID,
          filename: `image-${taskID}-${index}`,
        }))
      } else {
        items.push(resultItem({ index, src: urls[index], saved: false, taskID }))
      }
    }
  }
  const saved = items.filter((item) => item.saved)
  if (localHistoryID) removeLocalHistory(localHistoryID)
  if (taskID && saved.length) {
    history.value = [{
      id: taskID,
      prompt: asked.trim(),
      size,
      n,
      created_at: new Date().toISOString(),
      cover: api.studioImageFileURL(taskID, saved[0].index),
      files: saved.map((item) => ({ index: item.index })),
    }, ...history.value.filter((item) => item.id !== taskID && item.id !== localHistoryID)]
    historyNote.value = ''
    activeHistoryId.value = taskID
  }
  return { total: urls.length, saved: saved.length, items, taskID }
}

function clearReferences() {
  for (const item of localRefs.value) {
    if (item.preview && String(item.preview).startsWith('blob:')) URL.revokeObjectURL(item.preview)
  }
  localRefs.value = []
  referenceText.value = ''
}

async function send(opts = {}) {
  const key = apiKey.value.trim()
  if (!key) return fail('请填写 API Key')
  const askedModel = opts.model || model.value
  if (!askedModel) return fail('请选择模型。')
  if (unusable(askedModel)) return fail('当前 Key 不能调用这个模型。')
  const asked = opts.prompt != null ? opts.prompt : prompt.value
  if (!String(asked).trim()) return fail('请输入提示词')
  if (runeCount(asked) > 800) return fail('提示词不超过 800 个字符')
  if (uploading.value) return fail('参考图上传中')
  const urls = urlList()
  const urlError = validateURLs(urls)
  if (urlError) return fail(urlError)
  const ids = localRefs.value.filter((item) => item.status === 'ok' && item.id).map((item) => item.id)
  if (ids.length + urls.length > 10) return fail('参考图最多 10 张')
  const askedSize = opts.size || imageSize.value
  const n = Math.min(15, Math.max(1, Math.round(Number(opts.n ?? imageCount.value) || 1)))
  if (n + ids.length + urls.length > 15) return fail('参考图与生成张数合计不能超过 15 张')
  const total = localRefs.value.filter((item) => item.status === 'ok').reduce((sum, item) => sum + (item.size || 0), 0)
  if (total > maxBytes) return fail('参考图合计不能超过 30 MB')

  if (balanceKnown.value && estimateAmount.value != null && balanceTotal.value < estimateAmount.value) {
    const ok = await askConfirm({
      level: 'caution',
      title: '余额可能不足',
      message: '可用余额可能低于本次预估费用，仍要继续生成吗？',
      impact: [`本次预估费用约 ¥${formatMoney(estimateAmount.value)}`, `当前可用约 ¥${formatMoney(balanceTotal.value)}`],
      confirmText: '仍要生成',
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
    kind: 'images',
    status: 'pending',
    model: askedModel,
    size: askedSize,
    n,
    prompt: asked,
    startedAt: started,
    elapsedMs: 0,
    images: [],
  })
  const localHistoryID = `local-${crypto.randomUUID()}`
  history.value = [{
    id: localHistoryID,
    pending: true,
    prompt: String(asked).trim(),
    created_at: new Date().toISOString(),
  }, ...history.value]
  historyNote.value = ''
  activeHistoryId.value = localHistoryID

  abortCtrl = new AbortController()
  startWaitClock(turnID, started)
  try {
    const res = await callImages({
      apiKey: key,
      signal: abortCtrl.signal,
      body: imageRequestBody({
        model: askedModel,
        prompt: asked,
        n,
        size: askedSize,
        imageURLs: urls,
        referenceIDs: ids,
      }),
    })
    if (!res.ok) {
      const msg = `生成失败：${explainGatewayError(res.data, res.raw)}`
      stopWaitClock()
      removeLocalHistory(localHistoryID)
      patchTurn(turnID, { status: 'error', errorText: msg, elapsedMs: Date.now() - started })
      fail(msg)
      schedulePersistConversation()
      return
    }
    const shown = await presentResult(res.data, asked, askedSize, n, localHistoryID)
    if (!opts.keepPrompt) prompt.value = ''
    replaying.value = false
    clearReferences()
    error.value = ''
    stopWaitClock()
    patchTurn(turnID, {
      status: 'done',
      images: shown.items,
      savedCount: shown.saved,
      taskID: shown.taskID,
      elapsedMs: Date.now() - started,
      waitHint: '',
    })
    loadBalance()
    schedulePersistConversation()
  } catch (e) {
    stopWaitClock()
    removeLocalHistory(localHistoryID)
    const msg = e?.name === 'AbortError'
      ? '已停止等待。若上游已经受理，本次仍可能计费'
      : `生成失败：${e.message || '请求失败'}`
    patchTurn(turnID, { status: 'error', errorText: msg, elapsedMs: Date.now() - started })
    fail(msg)
    schedulePersistConversation()
  } finally {
    stopWaitClock()
    loading.value = false
    abortCtrl = null
  }
}

function stopWait() {
  abortCtrl?.abort()
}

function retryTurn(turn) {
  if (loading.value) return
  send({
    prompt: turn.prompt,
    model: turn.model,
    size: turn.size,
    n: turn.n,
    skipUserBubble: false,
  })
}

function replayParams(turn) {
  prompt.value = turn.prompt || ''
  if (turn.model && models.value.includes(turn.model)) model.value = turn.model
  if (ratios.includes(turn.size)) imageSize.value = turn.size
  if (turn.n) imageCount.value = turn.n
  replaying.value = true
  persistPrefs()
  nextTick(() => promptEl.value?.focus())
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
  if (preview.value?.turnId === turn.id) closePreview()
  schedulePersistConversation()
}

async function downloadOne(item) {
  error.value = ''
  composerNote.value = '开始下载'
  try {
    await downloadURL(item.downloadUrl || item.src, item.filename)
  } catch {
    composerNote.value = '下载失败，请稍后从历史记录重试'
    fail('下载失败，请稍后从历史记录重试')
  }
}

async function downloadEvery(turn) {
  error.value = ''
  composerNote.value = '开始下载'
  try {
    await downloadAllImages((turn?.images || []).map((item) => ({
      url: item.downloadUrl || item.src,
      filename: item.filename,
    })))
    composerNote.value = '若没有开始下载，请允许浏览器保存多个文件'
  } catch {
    composerNote.value = '下载失败，请稍后从历史记录重试'
    fail('下载失败，请稍后从历史记录重试')
  }
}

async function useAsReference(item) {
  if (!item) return
  if (refCount.value >= 10) return fail('参考图最多 10 张')
  const publicUrl = item.upstream && /^https?:\/\//i.test(item.upstream)
    ? item.upstream
    : (/^https?:\/\//i.test(item.src) ? item.src : '')
  if (publicUrl) {
    const rows = urlList()
    if (!rows.includes(publicUrl)) referenceText.value = [...rows, publicUrl].join('\n')
    urlPanelOpen.value = true
    composerNote.value = '已加入参考图链接'
    return
  }
  try {
    composerNote.value = '参考图上传中'
    const res = await fetch(item.src, { credentials: 'include' })
    if (!res.ok) throw new Error('fetch failed')
    const blob = await res.blob()
    const ext = (blob.type || '').includes('png') ? 'png' : 'jpg'
    const file = new File([blob], `${item.filename || 'ref'}.${ext}`, { type: blob.type || 'image/jpeg' })
    await addFiles([file])
  } catch {
    fail('无法把该结果设为参考图，请改用公网 URL 或重新上传')
  }
}

function openPreview(turn, index) {
  if (!turn?.images?.length) return
  const i = Math.max(0, Math.min(index, turn.images.length - 1))
  preview.value = {
    turnId: turn.id,
    index: i,
    images: turn.images,
    src: turn.images[i].src,
  }
}

function closePreview() {
  preview.value = null
}

function previewStep(delta) {
  if (!preview.value) return
  const next = preview.value.index + delta
  if (next < 0 || next >= preview.value.images.length) return
  preview.value = {
    ...preview.value,
    index: next,
    src: preview.value.images[next].src,
  }
}

function onPreviewKey(ev) {
  if (!preview.value) return
  if (ev.key === 'Escape') {
    ev.preventDefault()
    closePreview()
  } else if (ev.key === 'ArrowLeft') {
    ev.preventDefault()
    previewStep(-1)
  } else if (ev.key === 'ArrowRight') {
    ev.preventDefault()
    previewStep(1)
  }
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

function appendStyle(phrase) {
  const next = `${prompt.value || ''}${phrase}`
  if (runeCount(next) > 800) {
    fail('提示词不超过 800 个字符')
    return
  }
  prompt.value = next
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

function fillFromHistory(item) {
  if (item.pending) return
  prompt.value = item.prompt || ''
  if (ratios.includes(item.size)) imageSize.value = item.size
  if (item.n) imageCount.value = item.n
  replaying.value = true
  activeHistoryId.value = item.id
  persistPrefs()
  nextTick(() => promptEl.value?.focus())
}

async function copyPrompt(item) {
  try {
    await navigator.clipboard.writeText(item.prompt || '')
    composerNote.value = '已复制提示词'
  } catch {
    fail('复制失败')
  }
}

async function downloadCover(item) {
  const index = item.files?.[0]?.index ?? 0
  try {
    await downloadURL(api.studioImageFileURL(item.id, index, true), `image-${item.id}-${index}`)
  } catch {
    fail('下载失败，请稍后重试')
  }
}

function currentSettings() {
  return {
    studio: 'image',
    model: model.value || '',
    size: imageSize.value,
    n: Math.min(15, Math.max(1, Math.round(Number(imageCount.value) || 1))),
  }
}

function applySettings(settings) {
  if (!settings || typeof settings !== 'object') return
  if (settings.model && models.value.includes(settings.model)) {
    suppressModelWatch = true
    model.value = settings.model
    suppressModelWatch = false
  }
  if (ratios.includes(settings.size)) imageSize.value = settings.size
  if (settings.n) imageCount.value = settings.n
}

function serializeTurns() {
  return turns.value
    .filter((turn) => turn.status !== 'pending')
    .map((turn) => ({
      id: turn.id,
      role: turn.role,
      kind: turn.kind,
      text: turn.text,
      status: turn.status || 'done',
      model: turn.model,
      size: turn.size,
      n: turn.n,
      prompt: turn.prompt,
      errorText: turn.errorText,
      savedCount: turn.savedCount,
      elapsedMs: turn.elapsedMs,
      taskID: turn.taskID,
      historyID: turn.historyID,
      images: (turn.images || []).map((item) => ({
        key: item.key,
        index: item.index,
        src: item.src,
        downloadUrl: item.downloadUrl,
        upstream: item.upstream,
        saved: item.saved,
        taskID: item.taskID,
        filename: item.filename,
      })),
    }))
}

function hydrateTurns(rows) {
  return (Array.isArray(rows) ? rows : []).map((turn) => ({
    ...turn,
    images: (turn.images || []).map((item) => ({ ...item, ready: false })),
  }))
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
    const data = await api.listStudioConversations({ studio: 'image' })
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
  if (conversations.value.length) {
    await selectConversation(conversations.value[0].id, { skipSave: true })
    return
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
  if (!id || id === activeConversationId.value) return
  if (loading.value) return fail('生成进行中，请先停止或等待完成')
  conversationBusy.value = true
  try {
    if (!opts.skipSave && activeConversationId.value) await persistConversation({ silent: true })
    const data = await api.getStudioConversation(id, { studio: 'image' })
    activeConversationId.value = data.id
    turns.value = hydrateTurns(data.turns || [])
    applySettings(data.settings)
    replaying.value = false
    stickToBottom.value = true
    scrollLog(true)
    error.value = ''
    composerNote.value = ''
    upsertConversationListItem(data)
  } catch (e) {
    fail(e.message || '无法打开对话')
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
    impact: ['对话里的消息一并删除，不能撤销', '图片生成记录不会删除'],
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

function openHistory(item) {
  if (item.pending) return
  activeHistoryId.value = item.id
  fillFromHistory(item)
  error.value = ''
  composerNote.value = '已填入历史参数，可直接再次生成；需要时用「加入对话」写入当前对话流'
  const images = (item.files || []).map((file) => resultItem({
    index: file.index,
    src: api.studioImageFileURL(item.id, file.index),
    downloadUrl: api.studioImageFileURL(item.id, file.index, true),
    saved: true,
    taskID: item.id,
    filename: `image-${item.id}-${file.index}`,
  }))
  if (images.length) {
    openPreview({ id: `history-${item.id}`, images }, 0)
  }
}

function joinHistoryToChat(item) {
  if (item.pending) return
  if (!activeConversationId.value) return fail('请先创建或选择对话')
  fillFromHistory(item)
  const images = (item.files || []).map((file) => resultItem({
    index: file.index,
    src: api.studioImageFileURL(item.id, file.index),
    downloadUrl: api.studioImageFileURL(item.id, file.index, true),
    saved: true,
    taskID: item.id,
    filename: `image-${item.id}-${file.index}`,
  }))
  turns.value = turns.value.filter((turn) => !turn.historyID)
  if (item.prompt) pushTurn({ role: 'user', kind: 'text', text: item.prompt, historyID: item.id })
  if (images.length) {
    pushTurn({
      role: 'assistant',
      kind: 'images',
      status: 'done',
      historyID: item.id,
      model: item.public_model || model.value,
      size: item.size,
      n: item.n || images.length,
      prompt: item.prompt,
      savedCount: images.length,
      elapsedMs: null,
      images,
    })
  }
  schedulePersistConversation()
}

async function loadHistory(append) {
  historyNote.value = ''
  historyLoading.value = true
  try {
    const params = { limit: 30 }
    if (append && history.value.length) {
      const last = [...history.value].reverse().find((item) => !item.pending)
      if (last?.created_at && last?.id) {
        params.before_created_at = last.created_at
        params.before_id = last.id
      }
    }
    const data = await api.listStudioImages(params)
    const rows = data?.data || []
    if (append) {
      const seen = new Set(history.value.map((item) => item.id))
      history.value = [...history.value, ...rows.filter((row) => !seen.has(row.id))]
    } else {
      const pending = history.value.filter((item) => item.pending)
      history.value = [...pending, ...rows]
    }
    historyHasMore.value = rows.length >= 30
    historyNote.value = history.value.filter((item) => !item.pending).length
      ? ''
      : '还没有生成记录。生成完成后会自动出现在这里'
  } catch {
    if (!append) historyNote.value = '历史记录暂时无法加载'
  } finally {
    historyLoading.value = false
  }
}

function loadMoreHistory() {
  loadHistory(true)
}

watch(model, () => {
  if (suppressModelWatch) return
  applyPrefsFor(model.value)
  persistPrefs()
})

onMounted(async () => {
  apiKey.value = sessionStorage.getItem('playground_key') || ''
  if (route.query.model) model.value = String(route.query.model)
  loadModels()
  loadHistory(false)
  loadPrices()
  loadBalance()
  window.addEventListener('keydown', onPreviewKey)
  await loadConversations()
  try {
    await ensureActiveConversation()
  } catch (e) {
    conversationNote.value = e.message || '无法初始化对话'
  }
})

onBeforeUnmount(() => {
  stopWaitClock()
  abortCtrl?.abort()
  if (persistTimer) clearTimeout(persistTimer)
  if (activeConversationId.value) persistConversation({ silent: true })
  window.removeEventListener('keydown', onPreviewKey)
  for (const item of localRefs.value) {
    if (item.preview && String(item.preview).startsWith('blob:')) URL.revokeObjectURL(item.preview)
  }
})
</script>
