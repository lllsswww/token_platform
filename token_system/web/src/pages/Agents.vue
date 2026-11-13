<template>
  <section class="card">
    <p class="lead tight">
      每一步一次模型调用。步数上限写在定义里，默认 20。对外模型名就是映射页的
      <span class="mono">public_model</span>，把它指到 AI 渠道后，<router-link to="/playground">试调用</router-link>会走 Agent 而不是直连推理。
    </p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">Agent 已保存。<router-link to="/playground">试调用</router-link>选这个模型名即可看到步数与 request_id。</div>

    <div class="toolbar">
      <Can cap="agent.write">
        <button class="btn" type="button" @click="startCreate">新建 Agent</button>
      </Can>
    </div>

    <form v-if="editing" class="inset-form" @submit.prevent="save">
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
          <p class="muted tiny">作为系统提示发给模型。留空则用上面这段默认话术。</p>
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
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>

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
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import PublicModelField from '../components/PublicModelField.vue'
import TenantSelect from '../components/TenantSelect.vue'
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
const canWrite = computed(() => hasCap('agent.write'))
const canWriteTools = computed(() => hasCap('tool.write'))
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const enabledTools = computed(() => (tools.value || []).filter((t) => t.enabled && t.status === 'enabled'))

function emptyForm() {
  return { id: 0, tenant_id: '', name: '', public_model: '', max_steps: 20, status: 'active', tool_names: [], system_prompt: '', workflow_json: null }
}

async function load() {
  error.value = ''
  try {
    if (hasCap('tenant.read')) {
      try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
    }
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
  Object.assign(form, emptyForm())
  if (!canPickTenant.value && session.data_scope?.tenant_id) form.tenant_id = String(session.data_scope.tenant_id)
  editing.value = true
}

function startEdit(item) {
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
  })
  editing.value = true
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
