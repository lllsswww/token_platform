<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">Agent 已保存。<router-link to="/playground">试调用</router-link>选这个模型名即可看到步数与 request_id。</div>

    <div class="toolbar">
      <Can cap="agent.write">
        <button class="btn" type="button" @click="startCreate">新建 Agent</button>
      </Can>
    </div>

    <DraftFormModal
      :track="record"
      :open="editing"
      :title="form.id ? '编辑 Agent' : '新建 Agent'"
      subtitle="配置对外模型名、步数上限与工具；保存后可到试调用验证。"
      label="Agent"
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
          <input v-model="form.name" required placeholder="检索助手" />
        </div>
        <div style="grid-column: 1 / -1;">
          <PublicModelField v-model="form.public_model" kind="agent" placeholder="agent-helper 或从映射里选" />
        </div>
        <div>
          <label>步数上限</label>
          <input v-model.number="form.max_steps" type="number" min="1" max="50" />
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="active">启用</option>
            <option value="inactive">停用</option>
          </select>
        </div>
        <div style="grid-column: 1 / -1;">
          <label>提示词</label>
          <textarea
            v-model="form.system_prompt"
            placeholder="你是有限步数的助手。需要事实时调用工具。工具都是只读的。不要捏造工具结果。"
          ></textarea>
          <p class="muted tiny">作为系统提示发给模型。留空则删掉已发布版本并回到默认话术。改文字只追加提示词版本，不回退工具配置。</p>
          <p class="muted tiny" v-if="form.prompt_version_id">当前发布版本 #{{ form.prompt_version_id }}</p>
          <button v-if="form.id && form.prompt_version_id" class="btn link" type="button" @click="clearPromptVersions">取消发布，改回库内原文</button>
        </div>
        <div style="grid-column: 1 / -1;">
          <label>启用的工具</label>
          <div class="check-grid" style="margin-top:8px;">
            <label class="check" v-for="t in enabledTools" :key="t.id">
              <input type="checkbox" :value="t.name" v-model="form.tool_names" />
              <span><span class="mono">{{ t.name }}</span> <span class="muted">{{ describe(t) }}</span></span>
            </label>
            <p v-if="!enabledTools.length" class="muted tiny">没有已启用工具。到工具页打开，或只跑纯对话。</p>
          </div>
          <p v-if="!canWriteTools" class="muted tiny">你没有 tool.write，只能勾选已有工具，不能改 schema。</p>
        </div>
      </div>
      <p class="muted tiny" style="margin-top:10px;">含工具时建议 max_steps ≥ 2。超限返回 429 AGENT_STEP_LIMITED，内部步不会再冻一笔钱。</p>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>
    </DraftFormModal>

    <div class="account-grid">
      <article v-if="!items.length" class="account-card">
        <p class="muted">还没有 Agent。建好后去映射页把模型指到 <span class="mono">http://127.0.0.1:8085/v1</span>。</p>
      </article>
      <article v-for="item in items" :key="item.id" class="account-card">
        <div class="order-card-head">
          <div>
            <strong>{{ item.name }}</strong>
            <div class="muted tiny mono">{{ item.public_model }}</div>
          </div>
          <span class="badge" :class="item.status === 'active' ? 'on' : 'off'">{{ item.status === 'active' ? '启用' : '停用' }}</span>
        </div>
        <div class="muted tiny" style="margin-top:8px;">
          最多 {{ item.max_steps }} 步 · {{ (item.tool_names || []).join('、') || '无工具' }}
        </div>
        <div class="actions" style="margin-top:12px;" v-if="canWrite">
          <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
          <button class="btn link danger-text" type="button" @click="remove(item)">删除</button>
        </div>
      </article>
    </div>
    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import PublicModelField from '../components/PublicModelField.vue'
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
const tools = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const form = reactive(emptyForm())
const pageDraft = useDraftPage('agents')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'agent',
  open: editing,
  slot: () => (form.id ? `agent:${form.id}` : 'agent:new'),
  payload: () => ({
    id: form.id,
    tenant_id: form.tenant_id,
    name: form.name,
    public_model: form.public_model,
    max_steps: form.max_steps,
    status: form.status,
    tool_names: [...form.tool_names],
    system_prompt: form.system_prompt,
    workflow_json: form.workflow_json,
    prompt_version_id: form.prompt_version_id,
  }),
  title: () => (form.id ? '编辑 Agent' : '新建 Agent'),
  hint: () => form.name || form.public_model || '',
  apply(payload) {
    Object.assign(form, emptyForm(), payload)
    if (!Array.isArray(form.tool_names)) form.tool_names = []
  },
})
const recordDirty = record.dirty
const canWrite = computed(() => hasCap('agent.write'))
const canWriteTools = computed(() => hasCap('tool.write'))
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const enabledTools = computed(() => (tools.value || []).filter((t) => t.enabled && t.status === 'enabled'))

function emptyForm() {
  return { id: 0, tenant_id: '', name: '', public_model: '', max_steps: 20, status: 'active', tool_names: [], system_prompt: '', workflow_json: null, prompt_version_id: 0 }
}

async function load() {
  error.value = ''
  try {
    if (hasCap('tool.read') || hasCap('agent.write')) {
      try { tools.value = (await api.listTools()).items || [] } catch { tools.value = [] }
    }
    items.value = (await api.listAgents()).items || []
  } catch (e) {
    error.value = e.message
  }
}

function describe(item) {
  try {
    const obj = typeof item.schema_json === 'string' ? JSON.parse(item.schema_json) : item.schema_json
    return obj?.description || ''
  } catch {
    return ''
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
      public_model: item.public_model,
      max_steps: item.max_steps,
      status: item.status,
      tool_names: [...(item.tool_names || [])],
      system_prompt: item.system_prompt || '',
      workflow_json: item.workflow_json || null,
      prompt_version_id: item.prompt_version_id || 0,
    })
  })
}

async function clearPromptVersions() {
  if (!form.id) return
  const id = form.id
  const ok = await askConfirm('取消发布后，智能体改回库里保存的提示词。工具配置不动。已发布过的版本会被删掉。')
  if (!ok) return
  try {
    await api.deleteAgentPromptVersions(id)
    toast.success('已改回库内原文。')
    await load()
    const next = items.value.find((item) => item.id === id)
    if (next) startEdit(next)
  } catch (e) {
    toast.error(e)
  }
}

async function save() {
  saving.value = true
  try {
    const body = {
      tenant_id: Number(form.tenant_id),
      name: form.name.trim(),
      public_model: form.public_model.trim(),
      max_steps: Number(form.max_steps) || 20,
      status: form.status,
      tool_names: form.tool_names,
      system_prompt: form.system_prompt.trim(),
      workflow_json: form.workflow_json || undefined,
    }
    if (form.id) await api.updateAgent(form.id, body)
    else await api.createAgent(body)
    notice.value = 'saved'
    record.settle()
    editing.value = false
    await load()
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}

async function remove(item) {
  const ok = await askConfirm({
    level: 'danger',
    title: '删除 Agent',
    message: `删除 Agent「${item.name}」。`,
    impact: ['对外模型名不再可调用', '不能撤销，需要时只能重新创建'],
    expect: String(item.name),
    confirmText: '确认删除',
  })
  if (!ok) return
  try {
    await api.deleteAgent(item.id)
    notice.value = ''
    toast.success('已删除')
    await load()
  } catch (e) {
    toast.error(e)
  }
}

onMounted(load)
</script>
