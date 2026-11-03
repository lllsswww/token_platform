<template>
  <div>
    <p class="fee-banner">在线体验会对调用产生费用。<router-link to="/models">查看模型</router-link></p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div class="image-studio">
      <aside class="image-studio-side">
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
          <input v-model="apiKey" type="password" autocomplete="off" placeholder="sk-…" @change="loadModels" />
        </div>
        <div class="param-row">
          <label>比例</label>
          <div class="ratio-row image-studio-ratios">
            <button v-for="ratio in ratios" :key="ratio" type="button" :class="{ on: imageSize === ratio }" @click="imageSize = ratio">
              <i class="image-studio-shape" :style="ratioBox(ratio)"></i>
              <span>{{ ratio }}</span>
            </button>
          </div>
        </div>
        <div class="param-row">
          <label>张数</label>
          <input v-model.number="imageCount" type="number" min="1" max="15" step="1" />
        </div>
        <div class="param-row">
          <label>参考图</label>
          <label class="image-studio-drop" :class="{ over: dragOver }" @dragenter.prevent="dragOver = true" @dragover.prevent="dragOver = true" @dragleave.prevent="dragOver = false" @drop.prevent="onDrop">
            拖拽图片到这里，或点击从电脑选择
            <input class="image-studio-file" type="file" accept="image/jpeg,image/png" multiple @change="onPick" />
          </label>
          <div v-if="localRefs.length" class="image-studio-thumbs">
            <div v-for="item in localRefs" :key="item.localID" class="image-studio-thumb" :class="item.status">
              <img :src="item.preview" alt="" />
              <button v-if="item.status === 'error'" type="button" @click="retryRef(item)">重试</button>
              <button v-else type="button" @click="removeRef(item)">移除</button>
            </div>
          </div>
          <label class="image-studio-url-label">添加图片 URL</label>
          <textarea v-model="referenceText" placeholder="每行一个 http 或 https 地址"></textarea>
          <p v-if="refCount >= 6" class="muted tiny">超过 6 张时参考效果可能下降</p>
        </div>
      </aside>

      <section class="image-studio-stage">
        <div ref="logEl" class="image-studio-log">
          <div v-if="!turns.length" class="image-studio-empty">
            <p>发送提示词后显示结果</p>
          </div>
          <template v-for="turn in turns" :key="turn.id">
            <div v-if="turn.role === 'user'" class="image-studio-bubble user">{{ turn.text }}</div>
            <div v-else-if="turn.kind === 'images'" class="image-studio-bubble bot image-studio-reply">
              <div class="image-studio-status-row">
                <p class="image-studio-status">{{ turn.text }}</p>
                <button v-if="turn.images.length > 1" class="btn secondary" type="button" @click="downloadEvery(turn)">下载全部</button>
              </div>
              <div class="image-studio-grid" :class="gridClass(turn.images.length)">
                <div v-for="item in turn.images" :key="item.key" class="image-studio-cell" @click="preview = item.src">
                  <img :src="item.src" alt="生成结果" @error="useUpstream(item)" />
                  <button class="btn secondary" type="button" @click.stop="downloadOne(item)">下载</button>
                </div>
              </div>
            </div>
            <div v-else class="image-studio-bubble bot">{{ turn.text }}</div>
          </template>
        </div>
        <form class="image-studio-form" @submit.prevent="send">
          <textarea v-model="prompt" placeholder="输入提示词…"></textarea>
          <p class="image-studio-count">已输入 {{ promptCount }} / 800</p>
          <p v-if="promptCount > 800" class="image-studio-hint">提示词不超过 800 个字符</p>
          <p v-if="composerNote" class="muted tiny">{{ composerNote }}</p>
          <div class="image-studio-send">
            <button class="btn" type="submit" :disabled="sendDisabled">{{ sendLabel }}</button>
            <button v-if="loading" class="btn secondary" type="button" @click="stopWait">停止等待</button>
          </div>
        </form>
        <p class="disclaimer">图像走 POST /v1/images/generations，按生成张数计费。需要已发布的按张价格。</p>
      </section>

      <aside class="image-studio-history">
        <p class="image-studio-history-title">历史生成记录</p>
        <p v-if="historyNote" class="muted tiny">{{ historyNote }}</p>
        <div class="image-studio-strip">
          <button v-for="item in history" :key="item.id" type="button" class="image-studio-card" @click="openHistory(item)">
            <img v-if="item.cover" :src="item.cover" alt="" loading="lazy" />
            <span>{{ item.prompt || '（无提示词）' }}</span>
          </button>
        </div>
      </aside>
    </div>
    <div v-if="preview" class="image-studio-mask" @click.self="preview = ''">
      <img :src="preview" alt="原图" />
    </div>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api'
import { loadMappedModelMeta } from '../mapped-models'
import { loadGatewayModels, callImages, explainGatewayError, runeCount, imageRequestBody, downloadURL, downloadAllImages } from '../studio-call'

const ratios = ['1:1', '3:2', '4:3', '16:9', '9:16', '3:4', '21:9']
const maxBytes = 30 * 1024 * 1024
const oneBytes = 15 * 1024 * 1024
const route = useRoute()
const apiKey = ref('')
const models = ref([])
const callable = ref(null)
const model = ref('')
const imageSize = ref('3:2')
const imageCount = ref(1)
const referenceText = ref('')
const localRefs = ref([])
const prompt = ref('')
const loading = ref(false)
const error = ref('')
const composerNote = ref('')
const turns = ref([])
const logEl = ref(null)
const history = ref([])
const historyNote = ref('')
const preview = ref('')
const dragOver = ref(false)
const replaying = ref(false)
let abortCtrl = null
let waitTimer = 0
let waitGen = 0

const promptCount = computed(() => runeCount(prompt.value))
const uploading = computed(() => localRefs.value.some((item) => item.status === 'uploading'))
const refCount = computed(() => readyRefs().length + urlList().length)
const sendDisabled = computed(() => loading.value || uploading.value || !model.value || promptCount.value > 800)
const sendLabel = computed(() => (replaying.value ? '再次生成' : '发送'))

function gridClass(n) {
  if (n <= 1) return 'cols-1'
  if (n <= 4) return 'cols-2'
  return 'cols-3'
}

function scrollLog() {
  nextTick(() => {
    const el = logEl.value
    if (el) el.scrollTop = el.scrollHeight
  })
}

function pushTurn(turn) {
  const row = { id: crypto.randomUUID(), images: [], ...turn }
  turns.value = [...turns.value, row]
  scrollLog()
  return row.id
}

function patchTurn(id, fields) {
  const row = turns.value.find((item) => item.id === id)
  if (!row || Object.keys(fields).every((key) => row[key] === fields[key])) return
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

function urlList() {
  return referenceText.value.split(/\n/).map((item) => item.trim()).filter(Boolean)
}

function readyRefs() {
  return localRefs.value.filter((item) => item.status === 'ok' || item.status === 'uploading')
}

function fail(msg) {
  error.value = msg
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

function startWaitClock(progressID) {
  stopWaitClock()
  const gen = waitGen
  const started = Date.now()
  patchTurn(progressID, { text: '图片生成中' })
  waitTimer = setInterval(() => {
    if (gen !== waitGen) return
    const elapsed = Date.now() - started
    if (elapsed >= 90000) patchTurn(progressID, { text: '图片生成中，耗时较长，请不要关闭页面' })
    else if (elapsed >= 20000) patchTurn(progressID, { text: '图片生成中，通常还需要一些时间，请稍候' })
  }, 400)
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
  }
}

function useUpstream(item) {
  if (item.upstream && item.src !== item.upstream) item.src = item.upstream
}

async function probeSaved(taskID, index) {
  try {
    const res = await fetch(api.studioImageFileURL(taskID, index), { credentials: 'include' })
    return res.ok
  } catch {
    return false
  }
}

async function presentResult(data, asked, size, n) {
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
  if (taskID && saved.length) {
    history.value = [{
      id: taskID,
      prompt: asked.trim(),
      size,
      n,
      created_at: new Date().toISOString(),
      cover: api.studioImageFileURL(taskID, saved[0].index),
      files: saved.map((item) => ({ index: item.index })),
    }, ...history.value.filter((item) => item.id !== taskID)]
    historyNote.value = ''
  }
  return { total: urls.length, saved: saved.length, items }
}

function successStatus(shown) {
  const n = shown.total
  const m = shown.saved
  if (m === n && m > 0) return `已生成 ${n} 张，并已保存到历史记录`
  if (m > 0) return `已生成 ${n} 张。其中 ${m} 张已保存到历史记录，其余请先下载`
  return `已生成 ${n} 张。历史保存失败，请先下载`
}

function clearReferences() {
  for (const item of localRefs.value) {
    if (item.preview && String(item.preview).startsWith('blob:')) URL.revokeObjectURL(item.preview)
  }
  localRefs.value = []
  referenceText.value = ''
}

async function send() {
  const key = apiKey.value.trim()
  if (!key) return fail('请填写 API Key')
  if (!model.value) return fail('请选择模型。')
  if (unusable(model.value)) return fail('当前 Key 不能调用这个模型。')
  const asked = prompt.value
  if (!asked.trim()) return fail('请输入提示词')
  if (runeCount(asked) > 800) return fail('提示词不超过 800 个字符')
  if (uploading.value) return fail('参考图上传中')
  const urls = urlList()
  const urlError = validateURLs(urls)
  if (urlError) return fail(urlError)
  const ids = localRefs.value.filter((item) => item.status === 'ok' && item.id).map((item) => item.id)
  if (ids.length + urls.length > 10) return fail('参考图最多 10 张')
  const n = Math.min(15, Math.max(1, Math.round(Number(imageCount.value) || 1)))
  if (n + ids.length + urls.length > 15) return fail('参考图与生成张数合计不能超过 15 张')
  const total = localRefs.value.filter((item) => item.status === 'ok').reduce((sum, item) => sum + (item.size || 0), 0)
  if (total > maxBytes) return fail('参考图合计不能超过 30 MB')

  loading.value = true
  error.value = ''
  composerNote.value = ''
  const askedSize = imageSize.value
  pushTurn({ role: 'user', kind: 'text', text: asked })
  const progressID = pushTurn({ role: 'assistant', kind: 'progress', text: '图片生成中' })
  abortCtrl = new AbortController()
  startWaitClock(progressID)
  try {
    const res = await callImages({
      apiKey: key,
      signal: abortCtrl.signal,
      body: imageRequestBody({
        model: model.value,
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
      patchTurn(progressID, { text: msg })
      fail(msg)
      return
    }
    const shown = await presentResult(res.data, asked, askedSize, n)
    prompt.value = ''
    replaying.value = false
    clearReferences()
    error.value = ''
    stopWaitClock()
    pushTurn({ role: 'assistant', kind: 'images', text: successStatus(shown), images: shown.items })
  } catch (e) {
    stopWaitClock()
    const msg = e?.name === 'AbortError'
      ? '已停止等待。若上游已经受理，本次仍可能计费'
      : `生成失败：${e.message || '请求失败'}`
    patchTurn(progressID, { text: msg })
    fail(msg)
  } finally {
    stopWaitClock()
    loading.value = false
    abortCtrl = null
  }
}

function stopWait() {
  abortCtrl?.abort()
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

function openHistory(item) {
  prompt.value = item.prompt || ''
  if (ratios.includes(item.size)) imageSize.value = item.size
  if (item.n) imageCount.value = item.n
  replaying.value = true
  error.value = ''
  composerNote.value = ''
  const images = (item.files || []).map((file) => resultItem({
    index: file.index,
    src: api.studioImageFileURL(item.id, file.index),
    downloadUrl: api.studioImageFileURL(item.id, file.index, true),
    saved: true,
    taskID: item.id,
    filename: `image-${item.id}-${file.index}`,
  }))
  if (turns.value.some((turn) => turn.historyID === item.id)) return
  if (item.prompt) pushTurn({ role: 'user', kind: 'text', text: item.prompt, historyID: item.id })
  if (!images.length) return
  pushTurn({
    role: 'assistant',
    kind: 'images',
    historyID: item.id,
    text: `已生成 ${images.length} 张，并已保存到历史记录`,
    images,
  })
}

async function loadHistory() {
  historyNote.value = ''
  try {
    const data = await api.listStudioImages({ limit: 30 })
    history.value = data?.data || []
    historyNote.value = history.value.length ? '' : '还没有生成记录。生成完成后会自动出现在这里'
  } catch {
    historyNote.value = '历史记录暂时无法加载'
  }
}

onMounted(() => {
  apiKey.value = sessionStorage.getItem('playground_key') || ''
  if (route.query.model) model.value = String(route.query.model)
  loadModels()
  loadHistory()
})

onBeforeUnmount(() => {
  stopWaitClock()
  abortCtrl?.abort()
  for (const item of localRefs.value) {
    if (item.preview && String(item.preview).startsWith('blob:')) URL.revokeObjectURL(item.preview)
  }
})
</script>
