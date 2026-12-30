<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">
      <template v-if="noticePlayground">知识库已创建。上传文档后，到 <router-link to="/playground">试调用</router-link> 里选模型并勾选这个库。</template>
      <template v-else>{{ notice }}</template>
    </div>

    <div class="hero-row" v-if="items.length">
      <article class="hero-card">
        <div class="stat-kicker">知识库</div>
        <div class="stat-value"><span class="mono">{{ items.length }}</span></div>
        <div class="stat-sub">当前可见范围</div>
      </article>
      <article class="hero-card">
        <div class="stat-kicker">已就绪</div>
        <div class="stat-value"><span class="mono">{{ readyCount }}</span></div>
        <div class="stat-sub">可以检索问答</div>
      </article>
      <article class="hero-card">
        <div class="stat-kicker">文档 / 切片</div>
        <div class="stat-value"><span class="mono">{{ docCount }}</span><span class="stat-den">/ {{ chunkCount }}</span></div>
        <div class="stat-sub">切片来自向量库</div>
      </article>
    </div>

    <div class="toolbar">
      <Can cap="kb.write">
        <button class="btn" type="button" @click="startCreate">新建知识库</button>
      </Can>
    </div>

    <DraftFormModal
      :track="record"
      :open="editing"
      :title="form.id ? '编辑知识库' : '新建知识库'"
      subtitle="设置名称与问答提示词；上传文档后可在试调用里勾选此库。"
      label="知识库"
      wide
      :dirty="recordDirty"
      :resumed="formResumed"
    >
    <form class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div v-if="canPickTenant">
          <label>租户</label>
          <TenantSelect v-model="form.tenant_id" :tenants="tenants" required placeholder="选择租户" />
        </div>
        <div>
          <label>名称</label>
          <input v-model="form.name" required placeholder="客服手册" />
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="active">启用</option>
            <option value="disabled">停用</option>
          </select>
        </div>
        <div style="grid-column: 1 / -1;">
          <label>提示词</label>
          <textarea
            v-model="form.system_prompt"
            placeholder="你是知识库问答助手。只根据给定片段回答，并在句末用 [c1] 这种编号引用。不要编造片段里没有的事实。"
          ></textarea>
          <p class="muted tiny">问答时作为系统提示发给模型。留空则删掉已发布版本并回到默认话术。改文字会追加一个新版本，库里的旧文案仍留着。</p>
          <p class="muted tiny" v-if="form.prompt_version_id">当前发布版本 #{{ form.prompt_version_id }}</p>
          <button v-if="form.id && form.prompt_version_id" class="btn link" type="button" @click="clearPromptVersions">取消发布，改回库内原文</button>
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>
    </DraftFormModal>

    <div class="account-grid">
      <article v-if="!loading && items.length === 0" class="account-card">
        <p class="muted">还没有知识库。先建一个，再上传 .txt / .md / .csv / .json / .log。</p>
      </article>
      <article v-for="item in items" :key="item.id" class="account-card kb-card" :class="{ selected: selected === item.id }" @click="open(item.id)">
        <div class="order-card-head">
          <div>
            <strong>{{ item.name }}</strong>
            <div class="muted tiny">{{ item.tenant_name || ('租户 #' + item.tenant_id) }}</div>
          </div>
          <span class="badge" :class="indexClass(item.index_status)">{{ indexLabel(item.index_status) }}</span>
        </div>
        <div class="muted tiny" style="margin-top:8px;">{{ item.doc_count }} 篇 · {{ item.chunk_count }} 切片</div>
        <div class="actions" style="margin-top:12px;" v-if="canWrite" @click.stop>
          <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
        </div>
      </article>
    </div>
    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>

  <section v-if="detail" class="card">
    <div class="usage-head">
      <h2 class="section-label" style="margin:0;">{{ detail.knowledge_base.name }} 的文档</h2>
      <Can cap="kb.write">
        <label class="btn secondary btn-sm" style="cursor:pointer;">
          上传文件
          <input type="file" hidden accept=".txt,.md,.csv,.json,.log,text/plain" @change="onFile" />
        </label>
      </Can>
    </div>
    <p class="muted tiny">只接受 UTF-8 文本（.txt、.md、.csv、.json、.log）。PDF / Word 请先另存为 Markdown。下载走 15 分钟签名 URL，不会把二进制写进数据库。</p>
    <p class="muted tiny" v-if="detail.knowledge_base.system_prompt" style="margin-top:6px;">
      提示词：{{ detail.knowledge_base.system_prompt }}
      <template v-if="detail.knowledge_base.prompt_version_id"> · 发布版本 #{{ detail.knowledge_base.prompt_version_id }}</template>
    </p>

    <div class="table-wrap" style="margin-top:12px;">
      <table>
        <thead>
          <tr>
            <th>文件</th>
            <th>索引</th>
            <th class="num">切片</th>
            <th class="num">大小</th>
            <th v-if="canWrite">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!(detail.documents || []).length">
            <td :colspan="canWrite ? 5 : 4" class="muted">还没有文档。上传后会自动切片与向量化。</td>
          </tr>
          <tr v-for="doc in detail.documents" :key="doc.id">
            <td>
              <div>{{ doc.filename }}</div>
              <div class="muted tiny mono">{{ shortKey(doc.object_key) }}</div>
              <div class="muted tiny" v-if="doc.error_message">{{ doc.error_message }}</div>
            </td>
            <td><span class="badge" :class="indexClass(doc.index_status)">{{ indexLabel(doc.index_status) }}</span></td>
            <td class="num mono">{{ doc.chunk_count }}</td>
            <td class="num mono">{{ prettySize(doc.byte_size) }}</td>
            <td v-if="canWrite">
              <button class="btn link" type="button" @click="download(doc)">下载</button>
              <button class="btn link" type="button" @click="reindex(doc)">重新索引</button>
              <button class="btn link danger-text" type="button" @click="removeDoc(doc)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import { failWhen, usePolling } from '../composables/usePolling'
import Can from '../components/Can.vue'
import TenantSelect from '../components/TenantSelect.vue'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask: askConfirm } = useConfirm()
const toast = useToast()

const items = ref([])
const tenants = ref([])
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const notice = ref('')
const noticePlayground = ref(false)
const editing = ref(false)
const selected = ref(0)
const detail = ref(null)
const form = reactive(emptyForm())
const pageDraft = useDraftPage('knowledge-bases')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'kb',
  open: editing,
  slot: () => (form.id ? `kb:${form.id}` : 'kb:new'),
  payload: () => ({
    id: form.id,
    tenant_id: form.tenant_id,
    name: form.name,
    status: form.status,
    system_prompt: form.system_prompt,
    prompt_version_id: form.prompt_version_id,
  }),
  title: () => (form.id ? '编辑知识库' : '新建知识库'),
  hint: () => form.name || '',
  apply(payload) {
    Object.assign(form, emptyForm(), payload)
  },
})
const recordDirty = record.dirty
const canWrite = computed(() => hasCap('kb.write'))
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const readyCount = computed(() => items.value.filter((x) => x.index_status === 'ready').length)
const docCount = computed(() => items.value.reduce((n, x) => n + (x.doc_count || 0), 0))
const chunkCount = computed(() => items.value.reduce((n, x) => n + (x.chunk_count || 0), 0))

function emptyForm() {
  return { id: 0, tenant_id: '', name: '', status: 'active', system_prompt: '', prompt_version_id: 0 }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    items.value = (await api.listKnowledgeBases()).items || []
    if (selected.value) await open(selected.value, true)
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

function startCreate() {
  record.openFresh(() => {
    Object.assign(form, emptyForm())
    if (!canPickTenant.value && session.data_scope?.tenant_id) form.tenant_id = String(session.data_scope.tenant_id)
  })
}

function startEdit(item) {
  record.openFresh(() => {
    Object.assign(form, {
      id: item.id,
      tenant_id: String(item.tenant_id),
      name: item.name,
      status: item.status || 'active',
      system_prompt: item.system_prompt || '',
      prompt_version_id: item.prompt_version_id || 0,
    })
  })
}

async function save() {
  saving.value = true
  try {
    const body = {
      tenant_id: Number(form.tenant_id),
      name: form.name.trim(),
      status: form.status,
      system_prompt: form.system_prompt.trim(),
    }
    if (form.id) await api.updateKnowledgeBase(form.id, body)
    else await api.createKnowledgeBase(body)
    if (form.id) {
      notice.value = ''
      toast.success('知识库已更新。')
    } else {
      noticePlayground.value = true
      notice.value = 'created'
    }
    record.settle()
    editing.value = false
    await load()
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}

async function clearPromptVersions() {
  if (!form.id) return
  const id = form.id
  const ok = await askConfirm('取消发布后，问答改回库里保存的原文。已发布过的版本会被删掉。')
  if (!ok) return
  try {
    await api.deleteKnowledgePromptVersions(id)
    toast.success('已改回库内原文。')
    await load()
    const next = items.value.find((item) => item.id === id)
    if (next) startEdit(next)
  } catch (e) {
    toast.error(e)
  }
}

async function open(id, silent) {
  selected.value = id
  try {
    detail.value = await api.getKnowledgeBase(id)
  } catch (e) {
    if (!silent) toast.error(e)
  }
}

async function onFile(ev) {
  const file = ev.target.files && ev.target.files[0]
  ev.target.value = ''
  if (!file || !selected.value) return
  try {
    await api.uploadKbDocument(selected.value, file)
    toast.info('已上传，正在切片索引…')
    await open(selected.value)
    await load()
  } catch (e) {
    toast.error(e)
  }
}

async function reindex(doc) {
  try {
    await api.reindexKbDocument(doc.id)
    toast.info('已重新提交索引')
    await open(selected.value)
    await load()
  } catch (e) {
    toast.error(e)
  }
}

async function removeDoc(doc) {
  const ok = await askConfirm({
    level: 'danger',
    title: '删除知识库文档',
    message: `删除文档「${doc.filename}」。`,
    impact: ['原文会从对象存储移除', '不能撤销，需要时只能重新上传'],
    expect: String(doc.filename),
    confirmText: '确认删除',
  })
  if (!ok) return
  try {
    await api.deleteKbDocument(doc.id)
    toast.success('已删除')
    await open(selected.value)
    await load()
  } catch (e) {
    toast.error(e)
  }
}

async function download(doc) {
  try {
    const data = await api.presignKbDocument(doc.id)
    window.open(data.url, '_blank')
  } catch (e) {
    toast.error(e)
  }
}

function indexClass(s) {
  if (s === 'ready') return 'on'
  if (s === 'failed') return 'danger-badge'
  return 'warn'
}
function indexLabel(s) {
  if (s === 'ready') return '就绪'
  if (s === 'failed') return '失败'
  if (s === 'building') return '构建中'
  return s || '待处理'
}
function shortKey(key) {
  if (!key) return '—'
  return key.length > 36 ? `${key.slice(0, 18)}…${key.slice(-12)}` : key
}
function prettySize(n) {
  if (!n) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / 1024 / 1024).toFixed(1)} MB`
}

onMounted(load)
usePolling(failWhen(load, () => !!error.value), { interval: 8000 })
</script>
