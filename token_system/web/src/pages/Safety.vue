<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>

    <div class="toolbar">
      <button class="btn" :class="tab === 'words' ? '' : 'secondary'" type="button" @click="pickTab('words')">词库</button>
      <button class="btn" :class="tab === 'rules' ? '' : 'secondary'" type="button" @click="pickTab('rules')">规则</button>
      <button class="btn" :class="tab === 'hits' ? '' : 'secondary'" type="button" @click="pickTab('hits')">命中</button>
    </div>

    <div v-show="tab === 'words'">
      <div class="toolbar">
        <Can cap="safety.write">
          <button v-if="canGlobal" class="btn" type="button" @click="startList">新建词库</button>
        </Can>
      </div>
      <DraftFormModal
        :track="listRecord"
        :open="editingList"
        :title="listForm.id ? '编辑词库' : '新建词库'"
        subtitle="词库保存后约 2 秒内对新请求生效。"
        label="词库"
        :dirty="listDirty"
        :resumed="formResumed"
      >
      <form class="inset-form" @submit.prevent="saveList">
        <div class="grid2">
          <div>
            <label>名称</label>
            <input v-model="listForm.name" required maxlength="128" />
          </div>
          <div>
            <label>状态</label>
            <select v-model="listForm.status">
              <option value="enabled">启用</option>
              <option value="disabled">停用</option>
            </select>
          </div>
        </div>
        <div class="actions" style="margin-top: 14px;">
          <button class="btn secondary" type="button" @click="listRecord.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving">保存</button>
        </div>
      </form>
      </DraftFormModal>
      <table>
        <thead>
          <tr>
            <th>名称</th>
            <th>词条数</th>
            <th>状态</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="lists.length === 0">
            <td colspan="4" class="muted">还没有词库。不要把敏感词写进代码仓库。</td>
          </tr>
          <tr v-for="item in lists" :key="item.id">
            <td>{{ item.name }}</td>
            <td class="mono">{{ item.word_count }}</td>
            <td><span class="badge" :class="item.status === 'enabled' ? 'on' : 'off'">{{ item.status === 'enabled' ? '启用' : '停用' }}</span></td>
            <td>
              <button class="btn link" type="button" @click="openWords(item)">词条</button>
              <Can cap="safety.write">
                <template v-if="canGlobal">
                  <button class="btn link" type="button" @click="startEditList(item)">编辑</button>
                  <button class="btn link" type="button" @click="removeList(item)">删除</button>
                </template>
              </Can>
            </td>
          </tr>
        </tbody>
      </table>

      <div v-if="activeList" class="cap-group" style="margin-top: 18px;">
        <div class="toolbar">
          <h2 style="margin:0;">{{ activeList.name }} 的词条</h2>
          <button v-if="canWrite && canGlobal && !wordsOpen" class="btn btn-sm" type="button" @click="wordsOpen = true">导入词条</button>
        </div>
        <p class="muted" style="margin: 0 0 10px; font-size: 13px;">
          填<b>会原样出现在用户/系统文本里的词</b>，一行一个，最长 128 字。审核按子串命中，不是正则。
          手机号、身份证请到「规则」里建正则，不要把表达式写进词库。
          也可导入 txt / csv（一行一词，<code>#</code> 注释忽略，csv 只取第一列）。
          {{ wordsMasked ? '无写权限只显示脱敏词条。' : '重复词会重新启用。' }}
        </p>
        <DraftFormModal
          v-if="canWrite && canGlobal"
          :track="wordRecord"
          :open="wordsOpen"
          :title="`${activeList.name} · 导入词条`"
          subtitle="一行一个词。txt / csv 也可以拖进这个窗口。"
          label="导入词条"
          :dirty="wordDirty"
          :resumed="formResumed"
        >
        <form
          class="inset-form drop-zone"
          :class="{ 'is-over': wordDrag > 0 }"
          @submit.prevent="addWords"
          @dragenter.prevent="wordDrag++"
          @dragover.prevent
          @dragleave.prevent="wordDrag = Math.max(0, wordDrag - 1)"
          @drop.prevent="onDropWords"
        >
          <label>增量词条（一行一个，也可把 txt / csv 拖进这里）</label>
          <textarea v-model="wordText" rows="5" placeholder="违禁词A&#10;内部代号B&#10;# 以 # 开头的行会忽略"></textarea>
          <div class="actions" style="margin-top: 10px;">
            <button class="btn secondary" type="button" @click="wordRecord.askClose()">关闭</button>
            <button class="btn" type="submit" :disabled="saving">追加</button>
            <label class="btn secondary" style="cursor:pointer;">
              导入 txt / csv
              <input type="file" hidden accept=".txt,.csv,text/plain,text/csv" @change="onImportFile" />
            </label>
          </div>
        </form>
        </DraftFormModal>
        <table>
          <thead>
            <tr>
              <th>词</th>
              <th>状态</th>
              <th v-if="canWrite && canGlobal">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="words.length === 0">
              <td :colspan="canWrite && canGlobal ? 3 : 2" class="muted">这个词库还是空的</td>
            </tr>
            <tr v-for="w in words" :key="w.id">
              <td class="mono">{{ w.word }}</td>
              <td><span class="badge" :class="w.status === 'enabled' ? 'on' : 'off'">{{ w.status === 'enabled' ? '启用' : '停用' }}</span></td>
              <td v-if="canWrite && canGlobal">
                <button class="btn link" type="button" @click="toggleWord(w)">{{ w.status === 'enabled' ? '停用' : '启用' }}</button>
                <button class="btn link" type="button" @click="removeWord(w)">删除</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <div v-show="tab === 'rules'">
      <div class="toolbar">
        <Can cap="safety.write">
          <button class="btn" type="button" @click="startRule">新建规则</button>
        </Can>
      </div>
      <DraftFormModal
        :track="ruleRecord"
        :open="editingRule"
        :title="ruleForm.id ? '编辑规则' : '新建规则'"
        subtitle="范围用配置，不要按租户 id 写死。"
        label="内容安全规则"
        wide
        :dirty="ruleDirty"
        :resumed="formResumed"
      >
      <form class="inset-form" @submit.prevent="saveRule">
        <div class="hint-row">范围用配置，不要按租户 id 写死。输出审核勾选后只检 completion。</div>
        <div class="grid2">
          <div>
            <label>范围</label>
            <select v-model="ruleForm.scope" :disabled="!!ruleForm.id" @change="onRuleScope">
              <option v-if="canGlobal" value="global">全平台</option>
              <option value="tenant">租户</option>
              <option v-if="canGlobal" value="model">模型</option>
            </select>
          </div>
          <div v-if="ruleForm.scope === 'tenant'">
            <label>租户</label>
            <TenantSelect v-model="ruleForm.scope_id" :tenants="tenants" required number placeholder="请选择租户" />
          </div>
          <div v-if="ruleForm.scope === 'model' || ruleForm.scope === 'global' || ruleForm.scope === 'tenant'">
            <label>public_model（空=全部）</label>
            <input v-model="ruleForm.public_model" placeholder="可空" />
          </div>
          <div>
            <label>类型</label>
            <select v-model="ruleForm.kind">
              <option value="keyword">敏感词</option>
              <option value="regex">正则</option>
              <option value="model_review">审核模型</option>
            </select>
          </div>
          <div>
            <label>动作</label>
            <select v-model="ruleForm.action">
              <option value="block">拦截</option>
              <option value="replace">替换</option>
              <option value="alert">告警放行</option>
            </select>
          </div>
          <div v-if="ruleForm.kind === 'keyword'">
            <label>词库</label>
            <SearchSelect v-model="ruleForm.wordlist_id" :options="wordlistOptions" required number placeholder="请选择词库" search-placeholder="搜索词库" />
          </div>
          <div v-if="ruleForm.kind === 'regex'">
            <label>正则</label>
            <input v-model="ruleForm.pattern" required placeholder="例如 1\\d{10}" />
          </div>
          <div v-if="ruleForm.action === 'replace'">
            <label>替换为</label>
            <input v-model="ruleForm.replace" placeholder="***" />
          </div>
          <div v-if="ruleForm.kind === 'model_review'">
            <label>审核渠道 ID</label>
            <input v-model.number="ruleForm.review_channel_id" type="number" min="1" required />
          </div>
          <div v-if="ruleForm.kind === 'model_review'">
            <label>超时（毫秒）</label>
            <input v-model.number="ruleForm.timeout_ms" type="number" min="50" placeholder="800" />
          </div>
          <div v-if="ruleForm.kind === 'model_review'">
            <label>超时策略</label>
            <select v-model="ruleForm.timeout_policy">
              <option value="fail_open">失败放行</option>
              <option value="fail_closed">失败拒绝</option>
            </select>
          </div>
          <div v-if="ruleForm.kind === 'model_review'">
            <label>风险处理</label>
            <select v-model="ruleForm.on_risk">
              <option value="reject">风险即拒（CONTENT_RISKY）</option>
              <option value="alert">告警放行</option>
            </select>
          </div>
          <div>
            <label>状态</label>
            <select v-model="ruleForm.status">
              <option value="enabled">启用</option>
              <option value="disabled">停用</option>
            </select>
          </div>
          <div class="check-col">
            <label class="check"><input v-model="ruleForm.check_output" type="checkbox" /> 同时检输出</label>
            <label v-if="ruleForm.scope === 'tenant'" class="check">
              <input v-model="ruleForm.input_enabled" type="checkbox" /> 启用该租户输入审核
            </label>
          </div>
        </div>
        <div class="actions" style="margin-top: 14px;">
          <button class="btn secondary" type="button" @click="ruleRecord.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving">保存</button>
        </div>
      </form>
      </DraftFormModal>
      <table>
        <thead>
          <tr>
            <th>范围</th>
            <th>类型 / 动作</th>
            <th>输出</th>
            <th>状态</th>
            <th v-if="canWrite">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="rules.length === 0">
            <td :colspan="canWrite ? 5 : 4" class="muted">还没有规则。没有规则时请求照常转发。</td>
          </tr>
          <tr v-for="item in rules" :key="item.id">
            <td>{{ item.scope_name || item.scope }} <span v-if="item.public_model" class="muted">· {{ item.public_model }}</span></td>
            <td class="muted">{{ kindLabel(item.kind) }} / {{ actionLabel(item.action) }}</td>
            <td>{{ item.check_output ? '是' : '否' }}</td>
            <td><span class="badge" :class="item.status === 'enabled' ? 'on' : 'off'">{{ item.status === 'enabled' ? '启用' : '停用' }}</span></td>
            <td v-if="canWrite">
              <template v-if="canEditRule(item)">
                <button class="btn link" type="button" @click="startEditRule(item)">编辑</button>
                <button class="btn link" type="button" @click="removeRule(item)">删除</button>
              </template>
              <span v-else class="muted">平台规则</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-show="tab === 'hits'">
      <p class="muted" style="margin: 0 0 10px; font-size: 13px;">只读最近命中。日志不含原文命中片段。网关没有 Redis 时这里为空。</p>
      <table>
        <thead>
          <tr>
            <th>时间</th>
            <th>request_id</th>
            <th>规则</th>
            <th>动作</th>
            <th>累计</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="hits.length === 0">
            <td colspan="5" class="muted">{{ hitsHint }}</td>
          </tr>
          <tr v-for="(h, i) in hits" :key="h.request_id + i">
            <td>{{ h.at }}</td>
            <td class="mono">{{ h.request_id }}</td>
            <td class="mono">#{{ h.rule_id }} {{ h.kind }}{{ h.output ? ' · 输出' : '' }}</td>
            <td>{{ actionLabel(h.action) }}</td>
            <td class="mono">{{ h.count || 1 }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
</template>

<script setup>
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import TenantSelect from '../components/TenantSelect.vue'
import SearchSelect from '../components/SearchSelect.vue'
import { namedOptions } from '../select-options'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask: askConfirm } = useConfirm()
const toast = useToast()

const tab = ref('words')
const lists = ref([])
const words = ref([])
const wordsMasked = ref(true)
const rules = ref([])
const hits = ref([])
const hitsHint = ref('暂无命中')
const tenants = ref([])
const activeList = ref(null)
const error = ref('')
const editingList = ref(false)
const editingRule = ref(false)
const wordsOpen = ref(false)
const saving = ref(false)
const wordText = ref('')
const wordDrag = ref(0)
const canWrite = computed(() => hasCap('safety.write'))
const wordlistOptions = computed(() => namedOptions(lists.value))
const canGlobal = computed(() => session.data_scope?.type !== 'tenant')
const listForm = reactive({ id: null, name: '', status: 'enabled' })
const ruleForm = reactive(emptyRule())
const pageDraft = useDraftPage('safety')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const listRecord = pageDraft.track({
  kind: 'list',
  open: editingList,
  slot: () => (listForm.id ? `list:${listForm.id}` : 'list:new'),
  payload: () => ({ id: listForm.id, name: listForm.name, status: listForm.status }),
  title: () => (listForm.id ? '编辑词库' : '新建词库'),
  hint: () => listForm.name || '',
  apply(payload) {
    Object.assign(listForm, { id: payload.id ?? null, name: payload.name || '', status: payload.status || 'enabled' })
  },
})
const listDirty = listRecord.dirty
const wordRecord = pageDraft.track({
  kind: 'words',
  open: wordsOpen,
  isOpen: () => wordsOpen.value && !!activeList.value,
  slot: () => `words:${activeList.value?.id || 'new'}`,
  payload: () => ({ listId: activeList.value?.id || 0, text: wordText.value }),
  title: () => '导入词条',
  hint: () => activeList.value?.name || '',
  apply(payload) {
    wordText.value = payload.text || ''
    const found = lists.value.find((item) => item.id === payload.listId)
    if (found) activeList.value = found
  },
})
const wordDirty = wordRecord.dirty
const ruleRecord = pageDraft.track({
  kind: 'rule',
  open: editingRule,
  slot: () => (ruleForm.id ? `rule:${ruleForm.id}` : 'rule:new'),
  payload: () => ({ ...ruleForm }),
  title: () => (ruleForm.id ? '编辑规则' : '新建规则'),
  hint: () => kindLabel(ruleForm.kind),
  apply(payload) {
    Object.assign(ruleForm, emptyRule(), payload)
  },
})
const ruleDirty = ruleRecord.dirty

function pickTab(next) {
  pageDraft.requestLeave(() => {
    tab.value = next
    if (next !== 'words') {
      editingList.value = false
      wordsOpen.value = false
    }
    if (next !== 'rules') editingRule.value = false
  })
}

function emptyRule() {
  return {
    id: null,
    scope: canGlobal.value ? 'global' : 'tenant',
    scope_id: 0,
    public_model: '',
    kind: 'keyword',
    action: 'block',
    check_output: false,
    input_enabled: true,
    wordlist_id: 0,
    pattern: '',
    replace: '***',
    review_channel_id: 0,
    timeout_ms: 800,
    timeout_policy: 'fail_open',
    on_risk: 'reject',
    status: 'enabled',
  }
}

function kindLabel(k) {
  return { keyword: '敏感词', regex: '正则', model_review: '审核模型' }[k] || k
}
function actionLabel(a) {
  return { block: '拦截', replace: '替换', alert: '告警放行' }[a] || a
}
function canEditRule(item) {
  if (!canWrite.value) return false
  if (item.scope !== 'tenant' && !canGlobal.value) return false
  return true
}

async function load() {
  lists.value = (await api.listSafetyWordlists()).items || []
  rules.value = (await api.listSafetyRules()).items || []
  if (activeList.value) {
    const found = lists.value.find((l) => l.id === activeList.value.id)
    if (found) activeList.value = found
    await openWords(activeList.value)
  }
}

async function loadHits() {
  const data = await api.listSafetyHits()
  hits.value = data.items || []
  hitsHint.value = data.redis ? '暂无命中' : '网关未接 Redis，命中只打结构化日志'
}

function startList() {
  listRecord.openFresh(() => Object.assign(listForm, { id: null, name: '', status: 'enabled' }))
}
function startEditList(item) {
  listRecord.openFresh(() => Object.assign(listForm, { id: item.id, name: item.name, status: item.status }))
}
async function saveList() {
  saving.value = true
  error.value = ''
  try {
    const body = { name: listForm.name, status: listForm.status }
    if (listForm.id) await api.updateSafetyWordlist(listForm.id, body)
    else await api.createSafetyWordlist(body)
    listRecord.settle()
    editingList.value = false
    toast.success('已保存，约 2 秒内对新请求生效')
    await load()
  } catch (e) { toast.error(e) }
  finally { saving.value = false }
}
async function removeList(item) {
  const ok = await askConfirm({
    level: 'danger',
    title: '删除词库',
    message: `删除词库「${item.name}」。`,
    impact: ['词库里的全部词条一并删除', '引用该词库的关键词规则不再命中', '不能撤销'],
    expect: String(item.name),
    confirmText: '确认删除',
  })
  if (!ok) return
  try {
    await api.deleteSafetyWordlist(item.id)
    if (activeList.value?.id === item.id) {
      activeList.value = null
      words.value = []
    }
    toast.success('已删除')
    await load()
  } catch (e) { toast.error(e) }
}

async function openWords(item) {
  const wasOpen = wordsOpen.value
  activeList.value = item
  wordsOpen.value = true
  const data = await api.listSafetyWords(item.id)
  words.value = data.items || []
  wordsMasked.value = !!data.masked
  if (!wasOpen || !wordRecord.dirty.value) {
    await nextTick()
    wordRecord.present(false)
  }
}

function parseWordText(raw) {
  return String(raw || '')
    .split(/\r?\n/)
    .map((line) => {
      const trimmed = line.trim()
      if (!trimmed || trimmed.startsWith('#')) return ''
      const first = trimmed.includes(',') ? trimmed.split(',')[0].trim() : trimmed
      if (/^(word|词条|敏感词)$/i.test(first)) return ''
      return first
    })
    .filter(Boolean)
}

async function submitWords(raw, source) {
  const items = parseWordText(raw)
  if (!items.length) {
    error.value = '没有可导入的词条。请一行一个词，空行和 # 注释会跳过。'
    return
  }
  saving.value = true
  error.value = ''
  try {
    const data = await api.addSafetyWords(activeList.value.id, { words: items })
    wordRecord.settle()
    wordText.value = ''
    wordRecord.present(false)
    toast.success(`已从${source}追加 ${data.added ?? items.length} 条，约 2 秒内对新请求生效`)
    await load()
  } catch (e) { toast.error(e) }
  finally { saving.value = false }
}

async function addWords() {
  await submitWords(wordText.value, '粘贴')
}

async function importWordFile(file) {
  if (!file) return
  error.value = ''
  if (file.size > 2 * 1024 * 1024) {
    error.value = '词库文件请小于 2MB'
    return
  }
  try {
    await submitWords(await file.text(), file.name)
  } catch (e) { toast.error(e) }
}

async function onImportFile(ev) {
  const file = ev.target.files?.[0]
  ev.target.value = ''
  await importWordFile(file)
}

async function onDropWords(ev) {
  wordDrag.value = 0
  await importWordFile(ev.dataTransfer?.files?.[0])
}
async function toggleWord(w) {
  try {
    await api.updateSafetyWord(w.id, { status: w.status === 'enabled' ? 'disabled' : 'enabled' })
    toast.success('已更新')
    await openWords(activeList.value)
    await load()
  } catch (e) { toast.error(e) }
}
async function removeWord(w) {
  try {
    await api.deleteSafetyWord(w.id)
    await openWords(activeList.value)
    await load()
  } catch (e) { toast.error(e) }
}

function onRuleScope() {
  ruleForm.scope_id = 0
}
function startRule() {
  ruleRecord.openFresh(() => {
    Object.assign(ruleForm, emptyRule())
    onRuleScope()
    if (lists.value[0]) ruleForm.wordlist_id = lists.value[0].id
  })
}
function extraOf(item) {
  const e = item.extra || {}
  return typeof e === 'string' ? JSON.parse(e || '{}') : e
}
function startEditRule(item) {
  const extra = extraOf(item)
  ruleRecord.openFresh(() => Object.assign(ruleForm, {
    id: item.id,
    scope: item.scope,
    scope_id: item.scope_id,
    public_model: item.public_model || '',
    kind: item.kind,
    action: item.action,
    check_output: !!item.check_output,
    input_enabled: extra.input_enabled !== false,
    wordlist_id: extra.wordlist_id || 0,
    pattern: extra.pattern || '',
    replace: extra.replace || '***',
    review_channel_id: extra.review_channel_id || 0,
    timeout_ms: extra.timeout_ms || 800,
    timeout_policy: extra.timeout_policy || 'fail_open',
    on_risk: extra.on_risk || 'reject',
    status: item.status,
  }))
}
async function saveRule() {
  saving.value = true
  error.value = ''
  try {
    const extra = {}
    if (ruleForm.kind === 'keyword') extra.wordlist_id = Number(ruleForm.wordlist_id)
    if (ruleForm.kind === 'regex') extra.pattern = ruleForm.pattern
    if (ruleForm.action === 'replace') extra.replace = ruleForm.replace || '***'
    if (ruleForm.kind === 'model_review') {
      extra.review_channel_id = Number(ruleForm.review_channel_id)
      extra.timeout_ms = Number(ruleForm.timeout_ms) || 800
      extra.timeout_policy = ruleForm.timeout_policy
      extra.on_risk = ruleForm.on_risk
    }
    if (ruleForm.scope === 'tenant') extra.input_enabled = !!ruleForm.input_enabled
    const body = {
      scope: ruleForm.scope,
      scope_id: ruleForm.scope === 'tenant' ? Number(ruleForm.scope_id) : 0,
      public_model: ruleForm.public_model,
      kind: ruleForm.kind,
      action: ruleForm.action,
      check_output: !!ruleForm.check_output,
      extra,
      status: ruleForm.status,
    }
    if (ruleForm.id) await api.updateSafetyRule(ruleForm.id, body)
    else await api.createSafetyRule(body)
    ruleRecord.settle()
    editingRule.value = false
    toast.success('已保存，约 2 秒内对新请求生效')
    await load()
  } catch (e) { toast.error(e) }
  finally { saving.value = false }
}
async function removeRule(item) {
  const ok = await askConfirm({
    level: 'caution',
    title: '删除内容安全规则',
    message: `删除规则 #${item.id}（类型 ${item.kind}，范围 ${item.scope}${item.public_model ? `，模型 ${item.public_model}` : ''}）。`,
    impact: ['删除后对应范围的请求不再按这条规则检查', '不能撤销，需要时只能重新创建'],
    confirmText: '确认删除',
  })
  if (!ok) return
  try {
    await api.deleteSafetyRule(item.id)
    toast.success('已删除')
    await load()
  } catch (e) { toast.error(e) }
}

watch(tab, async (v) => {
  if (v === 'hits') {
    try { await loadHits() } catch (e) { error.value = e.message }
  }
})

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>

<style scoped>
.check-col {
  display: flex;
  flex-direction: column;
  gap: 8px;
  justify-content: center;
}
textarea {
  width: 100%;
  font: inherit;
}
</style>
