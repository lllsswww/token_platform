<template>
  <section class="card">
    <div class="toolbar">
      <button class="btn" type="button" @click="startJob">新建批量推理任务</button>
        <p class="muted tiny">任务按当前账号保存在本浏览器。Key 只留在本次会话，刷新后如果丢失，请重新新建。点「开始」后按行调用现有对话接口，每行单独计费。单任务最多 20 行。</p>
    </div>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="!tasks.length" class="empty-art">
      <svg viewBox="0 0 120 80" aria-hidden="true"><rect x="28" y="22" width="64" height="40" rx="6" fill="#efeaff"/><path d="M40 42h40M40 50h24" stroke="#6d4aff" stroke-width="3" stroke-linecap="round"/></svg>
      <p>还没有批量任务</p>
    </div>
    <div v-else class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>任务名称</th>
            <th>模型</th>
            <th>行数</th>
            <th>窗口</th>
            <th>状态</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="task in tasks" :key="task.id">
            <td>{{ task.name }}<div class="muted tiny">{{ task.desc || '—' }}</div></td>
            <td class="mono tiny">{{ task.model }}</td>
            <td>{{ task.done }}/{{ task.lines.length }}</td>
            <td>{{ task.hours }} 小时</td>
            <td>{{ task.status }}</td>
            <td>
              <button v-if="task.status === '待执行' || task.status === '执行中'" class="btn btn-sm" type="button" :disabled="runningId === task.id" @click="run(task)">开始</button>
              <button v-if="task.results.length" class="btn secondary btn-sm" type="button" @click="download(task)">下载结果</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>

  <DraftFormModal
    :track="record"
    :open="open"
    title="新建批量推理任务"
    subtitle="Key 只留在这次编辑里，关闭后需要重新填写。"
    label="新建批量推理任务"
    :dirty="recordDirty"
    :resumed="formResumed"
    secret-note
  >
      <form class="inset-form" @submit.prevent="create">
        <div class="param-row">
          <label>任务名称</label>
          <input v-model="form.name" required />
        </div>
        <div class="param-row">
          <label>任务描述</label>
          <input v-model="form.desc" />
        </div>
        <div class="param-row">
          <label>输入文件</label>
          <input type="file" accept=".txt,.jsonl,.json" required @change="onFile" />
          <p class="muted tiny">每行一条提示词，或 JSONL 的 prompt 字段。最多取前 20 行。</p>
        </div>
        <div class="param-row">
          <label>任务类型</label>
          <select v-model="form.model" required>
            <option value="" disabled>选择模型</option>
            <option v-for="id in models" :key="id" :value="id" :disabled="unusable(id)">{{ unusable(id) ? `${id}（当前 Key 不可调用）` : id }}</option>
          </select>
        </div>
        <div class="param-row">
          <label>API Key</label>
          <input v-model="form.apiKey" type="password" required placeholder="sk-…" @change="loadModels" />
        </div>
        <table class="price-table">
          <thead><tr><th>功能</th><th>价格</th></tr></thead>
          <tbody>
            <tr><td>缓存命中 tokens</td><td>{{ price.cache }}</td></tr>
            <tr><td>输入 tokens</td><td>{{ price.input }}</td></tr>
            <tr><td>输出 tokens</td><td>{{ price.output }}</td></tr>
          </tbody>
        </table>
        <p class="muted tiny">实际扣费以任务执行时的实时价格为准。缓存价未单列时显示为未单列。</p>
        <div class="param-row">
          <label>完成时间窗口（小时）</label>
          <input v-model.number="form.hours" type="number" min="1" max="168" />
        </div>
        <p class="muted tiny">从创建起算。窗口结束时未跑完的行记为过期，已完成的行仍可下载。</p>
        <div class="actions" style="margin-top: 14px;">
          <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
          <button class="btn" type="submit">新建批量推理任务</button>
        </div>
      </form>
  </DraftFormModal>
  <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
</template>

<script setup>
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { loadGatewayModels, callChat, assistantText, explainGatewayError } from '../studio-call'
import { loadMappedModels, loadMappedPrices } from '../mapped-models'
import { session } from '../auth'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import { millionPriceLabel } from '../token-price'

function scopeId() {
  return String(session.data_scope?.tenant_id || session.user?.id || '0')
}
function taskStorage() {
  return `batch-tasks-v1:${scopeId()}`
}
function keyStorage() {
  return `batch-keys-v1:${scopeId()}`
}
const tasks = ref([])
const open = ref(false)
const error = ref('')
const models = ref([])
const callable = ref(null)
const runningId = ref('')
const prices = ref([])
const form = reactive({ name: '', desc: '', model: '', apiKey: '', hours: 24, lines: [] })
const pageDraft = useDraftPage('batch-jobs')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'job',
  open,
  slot: () => 'job:new',
  payload: () => ({
    name: form.name,
    desc: form.desc,
    model: form.model,
    apiKey: form.apiKey,
    hours: form.hours,
    lines: [...form.lines],
  }),
  title: () => '新建批量推理任务',
  hint: () => form.name || '',
  secret: true,
  apply(payload) {
    form.name = payload.name || ''
    form.desc = payload.desc || ''
    form.model = payload.model || ''
    form.apiKey = ''
    form.hours = payload.hours || 24
    form.lines = Array.isArray(payload.lines) ? [...payload.lines] : []
  },
})
const recordDirty = record.dirty

function startJob() {
  record.openFresh(() => {})
}

const price = computed(() => {
  const row = prices.value.find((item) => item.public_model === form.model)
  const fmt = (v) => millionPriceLabel(v) || '未单列'
  return {
    cache: '未单列',
    input: row ? fmt(row.input_price) : '未单列',
    output: row ? fmt(row.output_price) : '未单列',
  }
})

function persist() {
  const slim = tasks.value.map(({ apiKey, ...rest }) => rest)
  localStorage.setItem(taskStorage(), JSON.stringify(slim))
  const keys = {}
  for (const task of tasks.value) {
    if (task.apiKey) keys[task.id] = task.apiKey
  }
  sessionStorage.setItem(keyStorage(), JSON.stringify(keys))
}

function onFile(ev) {
  const file = ev.target.files?.[0]
  form.lines = []
  if (!file) return
  const reader = new FileReader()
  reader.onload = () => {
    const text = String(reader.result || '')
    const lines = text.split(/\r?\n/).map((line) => line.trim()).filter(Boolean).slice(0, 20).map((line) => {
      if (line.startsWith('{')) {
        try {
          const obj = JSON.parse(line)
          return String(obj.prompt || obj.input || obj.text || line)
        } catch {
          return line
        }
      }
      return line
    })
    form.lines = lines
  }
  reader.readAsText(file)
}

function unusable(id) {
  return !!callable.value && !callable.value.has(id)
}

async function loadModels() {
  const key = form.apiKey.trim()
  if (key) sessionStorage.setItem('playground_key', key)
  try {
    models.value = await loadMappedModels()
  } catch (e) {
    error.value = e.message
    models.value = []
  }
  callable.value = null
  if (key) {
    try {
      callable.value = new Set(await loadGatewayModels(key))
    } catch (e) {
      if (!error.value) error.value = e.message
    }
  }
  const usable = models.value.filter((id) => !unusable(id))
  if (!usable.includes(form.model)) form.model = usable[0] || ''
}

function create() {
  if (!form.lines.length) {
    error.value = '请选择至少一行提示词的输入文件。'
    return
  }
  if (unusable(form.model)) {
    error.value = '当前 Key 不能调用这个模型。'
    return
  }
  tasks.value.unshift({
    id: crypto.randomUUID(),
    name: form.name.trim(),
    desc: form.desc.trim(),
    model: form.model,
    apiKey: form.apiKey.trim(),
    hours: Number(form.hours) || 24,
    lines: [...form.lines],
    results: [],
    done: 0,
    status: '待执行',
    createdAt: Date.now(),
  })
  persist()
  record.settle()
  open.value = false
  form.name = ''
  form.desc = ''
  form.lines = []
  error.value = ''
}

function expired(task) {
  return Date.now() > task.createdAt + task.hours * 3600 * 1000
}

async function run(task) {
  if (expired(task) && task.done < task.lines.length) {
    task.status = '已过期'
    persist()
    error.value = '完成窗口已过。已完成的行仍可下载。'
    return
  }
  const key = task.apiKey || ''
  if (!key) {
    error.value = '这个任务的 API Key 只保存在当前浏览器会话里。刷新后如果丢了，请重新新建任务。'
    return
  }
  runningId.value = task.id
  task.status = '执行中'
  error.value = ''
  try {
    for (let i = task.done; i < task.lines.length; i += 1) {
      if (expired(task)) {
        task.status = '已过期'
        break
      }
      const res = await callChat({
        apiKey: key,
        body: { model: task.model, messages: [{ role: 'user', content: task.lines[i] }] },
      })
      task.results.push(res.ok ? (assistantText(res.data) || '') : explainGatewayError(res.data, res.raw))
      task.done = i + 1
      persist()
    }
    if (task.status !== '已过期') task.status = '已完成'
  } catch (e) {
    error.value = e.message
    task.status = '待执行'
  } finally {
    runningId.value = ''
    persist()
  }
}

function download(task) {
  const body = task.results.map((line, i) => JSON.stringify({ prompt: task.lines[i], output: line })).join('\n')
  const blob = new Blob([body], { type: 'application/jsonl' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `${task.name || 'batch'}.jsonl`
  a.click()
  URL.revokeObjectURL(url)
}

watch(tasks, persist, { deep: true })

onMounted(async () => {
  try {
    tasks.value = JSON.parse(localStorage.getItem(taskStorage()) || '[]')
    const keys = JSON.parse(sessionStorage.getItem(keyStorage()) || '{}')
    tasks.value = tasks.value.map((task) => ({ ...task, apiKey: keys[task.id] || '' }))
  } catch {
    tasks.value = []
  }
  form.apiKey = sessionStorage.getItem('playground_key') || ''
  await loadModels()
  try {
    prices.value = await loadMappedPrices()
  } catch {
    prices.value = []
  }
})
</script>
