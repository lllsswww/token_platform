<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="toolbar">
      <Can cap="tool.write">
        <button class="btn" type="button" @click="startCreate">新建工具</button>
      </Can>
    </div>

    <DraftFormModal
      :track="record"
      :open="editing"
      :title="form.id ? '编辑工具' : '新建工具'"
      subtitle="名称保存后不能改。Schema 按 required 和 properties 校验 Agent 参数。"
      label="工具"
      wide
      :dirty="recordDirty"
      :resumed="formResumed"
    >
    <form class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>名称</label>
          <input v-model="form.name" required class="mono" placeholder="kb_search" :disabled="!!form.id" />
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="enabled">启用</option>
            <option value="disabled">停用</option>
          </select>
        </div>
        <div style="grid-column: 1 / -1;">
          <label>JSON Schema</label>
          <textarea v-model="form.schema_text" class="mono schema-box" required spellcheck="false"></textarea>
          <p class="muted tiny" :class="{ err: schemaHint.bad }">{{ schemaHint.text }}</p>
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
        <button class="btn" type="submit" :disabled="saving || schemaHint.bad">保存</button>
      </div>
    </form>
    </DraftFormModal>

    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>工具</th>
            <th>说明</th>
            <th>平台</th>
            <th>当前租户</th>
            <th v-if="canWrite">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!items.length">
            <td :colspan="canWrite ? 5 : 4" class="muted">还没有工具。启动控制面后会预置 time_now / echo / kb_search。</td>
          </tr>
          <tr v-for="item in items" :key="item.id">
            <td class="mono">{{ item.name }}</td>
            <td>{{ describe(item) }}</td>
            <td><span class="badge" :class="item.status === 'enabled' ? 'on' : 'off'">{{ item.status === 'enabled' ? '启用' : '停用' }}</span></td>
            <td>
              <span class="badge" :class="item.enabled ? 'on' : 'off'">{{ item.enabled ? '可用' : '关闭' }}</span>
            </td>
            <td v-if="canWrite">
              <button class="btn link" type="button" @click="startEdit(item)">编辑 schema</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'

const items = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const form = reactive({ id: 0, name: '', status: 'enabled', schema_text: '' })
const pageDraft = useDraftPage('tools')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'tool',
  open: editing,
  slot: () => (form.id ? `tool:${form.id}` : 'tool:new'),
  payload: () => ({ id: form.id, name: form.name, status: form.status, schema_text: form.schema_text }),
  title: () => (form.id ? '编辑工具' : '新建工具'),
  hint: () => form.name || '',
  apply(payload) {
    form.id = payload.id || 0
    form.name = payload.name || ''
    form.status = payload.status || 'enabled'
    form.schema_text = payload.schema_text || ''
  },
})
const recordDirty = record.dirty
const canWrite = computed(() => hasCap('tool.write'))
const schemaHint = computed(() => {
  try {
    const obj = JSON.parse(form.schema_text || '{}')
    if (!obj || typeof obj !== 'object' || Array.isArray(obj)) return { bad: true, text: '必须是 JSON 对象' }
    if (obj.type && obj.type !== 'object') return { bad: true, text: 'type 应为 object' }
    return { bad: false, text: 'schema 可保存。Agent 调用时会按 required / properties 校验参数。' }
  } catch {
    return { bad: true, text: 'JSON 无法解析' }
  }
})

async function load() {
  error.value = ''
  try {
    items.value = (await api.listTools()).items || []
  } catch (e) {
    error.value = e.message
  }
}

function describe(item) {
  try {
    const obj = typeof item.schema_json === 'string' ? JSON.parse(item.schema_json) : item.schema_json
    return obj?.description || '—'
  } catch {
    return '—'
  }
}

function blankTool() {
  form.id = 0
  form.name = ''
  form.status = 'enabled'
  form.schema_text = JSON.stringify({
    type: 'object',
    description: '只读工具',
    properties: {},
    additionalProperties: false,
  }, null, 2)
}

function startCreate() {
  record.openFresh(blankTool)
}

function startEdit(item) {
  record.openFresh(() => {
    form.id = item.id
    form.name = item.name
    form.status = item.status
    try {
      const obj = typeof item.schema_json === 'string' ? JSON.parse(item.schema_json) : item.schema_json
      form.schema_text = JSON.stringify(obj, null, 2)
    } catch {
      form.schema_text = String(item.schema_json || '{}')
    }
  })
}

async function save() {
  if (schemaHint.value.bad) return
  saving.value = true
  error.value = ''
  try {
    const body = { name: form.name.trim(), status: form.status, schema_json: JSON.parse(form.schema_text) }
    if (form.id) await api.updateTool(form.id, body)
    else await api.createTool(body)
    notice.value = '工具已保存。没有 tool.write 的人不能改 schema，但仍可在 Agent 页勾选。'
    record.settle()
    editing.value = false
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>
