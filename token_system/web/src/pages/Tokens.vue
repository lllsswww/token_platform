<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div v-if="issued" class="alert ok">
      请立即复制明文 Key，关闭后无法再查看：
      <div class="secret-box mono">{{ issued }}</div>
      <button class="btn secondary btn-sm" type="button" @click="copyIssued">复制</button>
    </div>

    <DataTable
      :columns="columns"
      v-bind="list.bind"
      row-key="id"
      search-placeholder="搜索名称、密钥前缀或租户"
      :empty-text="emptyHint"
      @page="list.goPage"
      @sort="list.sortBy"
      @search="list.search"
      @retry="list.reload"
    >
      <template #toolbar>
        <Can cap="token.issue">
          <button class="btn" type="button" @click="startCreate">签发 API Key</button>
        </Can>
        <label class="inline-filter">
          <span class="muted">状态</span>
          <select v-model="list.filters.status" data-filter-status @change="list.refilter()">
            <option value="all">全部</option>
            <option value="pending">待激活</option>
            <option value="active">生效</option>
            <option value="frozen">已冻结</option>
            <option value="rotating">轮换中</option>
            <option value="expired">已过期</option>
            <option value="revoked">已吊销</option>
          </select>
        </label>
      </template>

      <template #above>
        <DraftFormModal
          :track="record"
          :open="editing"
          :title="form.id ? '编辑 API Key' : '签发 API Key'"
          subtitle="设置持有人、模型与 IP 限制；明文密钥仅在签发成功时展示一次。"
          label="API Key"
          wide
          :dirty="recordDirty"
          :resumed="formResumed"
        >
        <form class="inset-form" @submit.prevent="save">
          <div class="grid2">
            <div>
              <label>名称</label>
              <input v-model="form.name" required placeholder="生产调用" :disabled="!!form.id" />
            </div>
            <div v-if="canAssign">
              <label>分配给</label>
              <select v-model="form.user_id" :disabled="!!form.id" required>
                <option value="" disabled>请选择</option>
                <option value="shared">共享 Key（不计入任何成员上限）</option>
                <option v-for="m in members" :key="m.user_id" :value="String(m.user_id)">{{ m.email || m.display_name || m.user_id }}</option>
              </select>
              <p class="muted tiny">指定持有人后，调用计入该成员的月上限。共享 Key 不计入任何成员上限。</p>
            </div>
            <div v-if="canPickTenant">
              <label>归属租户</label>
              <TenantSelect v-model="form.tenant_id" :tenants="tenants" required number show-status placeholder="请选择" :disabled="!!form.id" />
            </div>
            <div>
              <label>过期时间（可选，空=永不过期）</label>
              <input v-model="form.expire_at" type="datetime-local" :disabled="!!form.id" />
            </div>
            <div v-if="!form.id">
              <label>签发状态</label>
              <select v-model="form.status" :disabled="!!form.id">
                <option value="active">生效（立即可用）</option>
                <option value="pending">待激活（首次成功调用后生效）</option>
              </select>
            </div>
            <div style="grid-column: 1 / -1;">
              <label>允许的 public_model（空=不额外限制）</label>
              <input v-model="form.allowed_models_text" placeholder="demo-model, other-model" />
              <p class="muted tiny">逗号分隔。只限制这一把 Key；租户开通列表仍会生效。</p>
            </div>
            <div style="grid-column: 1 / -1;">
              <label>IP 白名单 CIDR（空=不限制）</label>
              <input v-model="form.ip_allowlist_text" placeholder="10.0.0.0/8, 192.168.1.1" />
              <p class="muted tiny">逗号分隔。未命中返回 403 IP_NOT_ALLOWED。不要按租户写免检。</p>
            </div>
            <p v-if="portal && canIssue && !canAssign" class="muted tiny" style="grid-column: 1 / -1;">这把 Key 只属于当前账号，费用记在企业账单上。</p>
          </div>
          <div class="actions" style="margin-top: 14px;">
            <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
            <button class="btn" type="submit" :disabled="saving">{{ form.id ? '保存' : '签发' }}</button>
          </div>
        </form>
        </DraftFormModal>
      </template>

      <template #cell-key="{ row: item }">
        <span>sk-{{ item.token_prefix }}…</span>
        <button class="key-copy" type="button" @click="copyPrefix(item)">复制</button>
      </template>
      <template #cell-status="{ row: item }">
        <span class="badge" :class="statusClass(item.status)">{{ statusLabel(item.status) }}</span>
      </template>
      <template #cell-holder="{ row: item }">{{ holderLabel(item) }}</template>
      <template #cell-cidr="{ row: item }"><span class="muted">{{ cidrText(item) }}</span></template>
      <template #cell-models="{ row: item }"><span class="muted">{{ modelText(item) }}</span></template>
      <template #cell-expire_at="{ row: item }"><span class="muted">{{ formatTime(item.expire_at) }}</span></template>
      <template #cell-actions="{ row: item }">
        <button v-if="canEdit(item)" class="btn link" type="button" @click="startEdit(item)">编辑</button>
        <button v-if="canWrite && canFreeze(item)" class="btn link" type="button" @click="freeze(item)">冻结</button>
        <button v-if="canWrite && item.status === 'frozen'" class="btn link" type="button" @click="unfreeze(item)">解冻</button>
        <button v-if="canWrite && canRotate(item)" class="btn link" type="button" @click="rotate(item)">轮换</button>
        <button v-if="canWrite && canBlacklist(item) && !ownKeysOnly" class="btn link" type="button" @click="blacklist(item)">拉黑</button>
        <button v-if="canRevoke && item.status !== 'revoked'" class="btn link" type="button" @click="revoke(item)">吊销</button>
        <span v-if="item.status === 'revoked'" class="muted">—</span>
      </template>
    </DataTable>
    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import TenantSelect from '../components/TenantSelect.vue'
import DataTable from '../components/DataTable.vue'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import { usePagedList } from '../composables/usePagedList'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask } = useConfirm()
const toast = useToast()

// server-paged; the status select is a server filter (revoked keys are hidden by
// the backend unless asked for), q searches name, key prefix and tenant name
// (the empty text already names the status, so the status alone is not "filtered")
const list = usePagedList(({ status, ...rest }) => api.listTokens(status, rest), {
  filters: { status: 'all' },
})
const tenants = ref([])
const error = ref('')
const notice = ref('')
const issued = ref('')
const editing = ref(false)
const saving = ref(false)
const canRevoke = computed(() => hasCap('token.revoke'))
const canIssue = computed(() => hasCap('token.issue'))
const canWrite = computed(() => hasCap('token.write'))
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const canAssign = computed(() => hasCap('member.read') && hasCap('token.issue'))
const ownKeysOnly = computed(() => portal.value && !canAssign.value)
const members = ref([])
const canOperate = computed(() => canRevoke.value || canIssue.value || canWrite.value)
const portal = computed(() => session.data_scope?.type === 'tenant')
const form = reactive({
  id: null,
  name: '',
  tenant_id: 0,
  user_id: '',
  expire_at: '',
  status: 'active',
  allowed_models_text: '',
  ip_allowlist_text: '',
})
const pageDraft = useDraftPage('tokens')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'token',
  open: editing,
  slot: () => (form.id ? `token:${form.id}` : 'token:new'),
  payload: () => ({
    id: form.id,
    name: form.name,
    tenant_id: form.tenant_id,
    user_id: form.user_id,
    expire_at: form.expire_at,
    status: form.status,
    allowed_models_text: form.allowed_models_text,
    ip_allowlist_text: form.ip_allowlist_text,
  }),
  title: () => (form.id ? '编辑 API Key' : '签发 API Key'),
  hint: () => form.name || '',
  apply(payload) {
    Object.assign(form, {
      id: null,
      name: '',
      tenant_id: 0,
      user_id: '',
      expire_at: '',
      status: 'active',
      allowed_models_text: '',
      ip_allowlist_text: '',
    }, payload)
  },
})
const recordDirty = record.dirty

const emptyHint = computed(() => {
  if (list.filters.status === 'all') return '还没有 API Key（已吊销的默认不显示）'
  return `没有「${statusLabel(list.filters.status)}」的 API Key`
})

const columns = computed(() => [
  { key: 'name', title: portal.value ? '描述' : '名称', sortable: true },
  { key: 'key', title: '密钥', cellClass: 'mono key-hover' },
  { key: 'status', title: '状态', sortable: true },
  { key: 'tenant_name', title: '归属租户', sortable: true, sortKey: 'tenant', optional: true },
  { key: 'holder', title: '持有人', optional: true },
  { key: 'cidr', title: 'CIDR', optional: true },
  { key: 'models', title: '允许模型', optional: true },
  { key: 'expire_at', title: '过期时间', sortable: true },
  ...(canOperate.value ? [{ key: 'actions', title: '操作' }] : []),
])

function formatTime(v) {
  if (!v) return '永不过期'
  return String(v).replace('T', ' ').slice(0, 19)
}

function modelText(item) {
  const list = item.allowed_models || []
  if (!list.length) return '不额外限制'
  return list.join(', ')
}

function cidrText(item) {
  const list = item.ip_allowlist || []
  if (!list.length) return '不限制'
  return list.join(', ')
}

function holderLabel(item) {
  if (!item.user_id) return '未分配 · 不计入成员上限'
  return item.owner_name || `用户 #${item.user_id}`
}

function statusLabel(status) {
  switch (status) {
    case 'pending':
      return '待激活'
    case 'active':
      return '生效'
    case 'frozen':
      return '已冻结'
    case 'expired':
      return '已过期'
    case 'revoked':
      return '已吊销'
    case 'rotating':
      return '轮换中'
    default:
      return status || '—'
  }
}

function statusClass(status) {
  if (status === 'active') return 'on'
  if (status === 'pending' || status === 'rotating') return 'warn'
  if (status === 'frozen') return 'tone-frozen'
  if (status === 'revoked' || status === 'expired') return 'off'
  return 'off'
}

function parseList(text) {
  return String(text || '')
    .split(/[,，\s]+/)
    .map((s) => s.trim())
    .filter(Boolean)
}

function canEdit(item) {
  return (canIssue.value || canWrite.value) && item.status !== 'revoked' && item.status !== 'expired'
}

function canFreeze(item) {
  return item.status === 'active' || item.status === 'pending' || item.status === 'rotating'
}

function canRotate(item) {
  return item.status === 'active' || item.status === 'pending' || item.status === 'rotating'
}

function canBlacklist(item) {
  return item.status !== 'revoked'
}

// the lists the create form picks from; the token table itself is the paged list
async function loadForm() {
  if (canAssign.value) {
    try {
      const data = await api.listMembers()
      members.value = (data.items || []).filter((m) => m.status === 'active')
    } catch {
      members.value = []
    }
  }
}

function startCreate() {
  record.openFresh(() => {
    notice.value = ''
    issued.value = ''
    Object.assign(form, {
      id: null,
      name: '',
      tenant_id: canPickTenant.value ? 0 : Number(session.data_scope?.tenant_id || 0),
      user_id: '',
      expire_at: '',
      status: 'active',
      allowed_models_text: '',
      ip_allowlist_text: '',
    })
  })
}

function startEdit(item) {
  record.openFresh(() => {
    notice.value = ''
    issued.value = ''
    Object.assign(form, {
      id: item.id,
      name: item.name,
      tenant_id: item.tenant_id,
      user_id: '',
      expire_at: '',
      status: item.status,
      allowed_models_text: (item.allowed_models || []).join(', '),
      ip_allowlist_text: (item.ip_allowlist || []).join(', '),
    })
  })
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  issued.value = ''
  try {
    if (form.id) {
      await api.updateToken(form.id, {
        allowed_models: parseList(form.allowed_models_text),
        ip_allowlist: parseList(form.ip_allowlist_text),
      })
      record.settle()
      editing.value = false
      notice.value = '已更新。删缓存后新请求立即按新 CIDR / 模型生效'
      await list.reload()
      return
    }
    const body = {
      name: form.name,
      tenant_id: form.tenant_id,
      status: form.status,
      expire_at: form.expire_at
        ? (form.expire_at.length === 16 ? form.expire_at + ':00' : form.expire_at)
        : '',
      allowed_models: parseList(form.allowed_models_text),
      ip_allowlist: parseList(form.ip_allowlist_text),
    }
    if (canAssign.value) {
      if (!form.user_id) {
        error.value = '请选择持有人，或选择共享 Key'
        return
      }
      if (form.user_id === 'shared') body.shared = true
      else body.user_id = Number(form.user_id)
    }
    const data = await api.createToken(body)
    record.settle()
    editing.value = false
    issued.value = data.plaintext || ''
    notice.value = '已签发 API Key，明文只展示这一次'
    await list.reload()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function copyIssued() {
  try {
    await navigator.clipboard.writeText(issued.value)
    notice.value = '已复制到剪贴板'
  } catch {
    notice.value = '请手动复制'
  }
}

async function copyPrefix(item) {
  const text = `sk-${item.token_prefix}…`
  try {
    await navigator.clipboard.writeText(text)
    notice.value = '已复制前缀。完整密钥只在签发时出现一次。'
  } catch {
    notice.value = '请手动复制'
  }
}

async function revoke(item) {
  const ok = await ask({
    level: 'danger',
    title: '吊销 API Key',
    message: `吊销「${item.name}」(sk-${item.token_prefix}…)？`,
    impact: ['吊销后立即失效，无法恢复。', '使用这个 Key 的调用方会马上收到错误。'],
    expect: item.name || item.token_prefix,
    confirmText: '吊销',
  })
  if (!ok) return
  error.value = ''
  notice.value = ''
  try {
    await api.revokeToken(item.id)
    notice.value = '已吊销，已从列表隐藏。可在状态下拉选择「已吊销」查看。'
    await list.reload()
  } catch (e) {
    toast.error(e)
  }
}

async function freeze(item) {
  const ok = await ask({
    level: 'caution',
    title: '冻结 API Key',
    message: `冻结「${item.name}」？`,
    impact: ['新请求立即返回 401 TOKEN_FROZEN。', '可以随时解冻。'],
    confirmText: '冻结',
  })
  if (!ok) return
  error.value = ''
  notice.value = ''
  try {
    await api.freezeToken(item.id)
    notice.value = '已冻结，新请求立即拒绝'
    await list.reload()
  } catch (e) {
    toast.error(e)
  }
}

async function unfreeze(item) {
  error.value = ''
  notice.value = ''
  try {
    await api.unfreezeToken(item.id)
    notice.value = '已解冻'
    await list.reload()
  } catch (e) {
    error.value = e.message
  }
}

async function rotate(item) {
  const ok = await ask({
    level: 'caution',
    title: '轮换 API Key',
    message: `轮换「${item.name}」？`,
    impact: ['会签发新的明文 Key，只展示一次。', '旧 Key 在宽限期内仍可用，宽限结束自动作废。'],
    confirmText: '轮换',
  })
  if (!ok) return
  error.value = ''
  notice.value = ''
  issued.value = ''
  try {
    const data = await api.rotateToken(item.id)
    issued.value = data.plaintext || ''
    notice.value = '已轮换。新明文只展示这一次；旧 Key 宽限结束自动作废'
    await list.reload()
  } catch (e) {
    toast.error(e)
  }
}

async function blacklist(item) {
  const ok = await ask({
    level: 'danger',
    title: '写入平台黑名单',
    message: `把 sk-${item.token_prefix}… 写入平台黑名单？`,
    impact: ['新请求立即返回 403 BLACKLISTED。', '可以在黑名单页解除。'],
    expect: item.name || item.token_prefix,
    confirmText: '拉黑',
  })
  if (!ok) return
  error.value = ''
  notice.value = ''
  try {
    await api.blacklistToken(item.id, { reason: 'ops' })
    notice.value = '已拉黑。可在黑名单页解除'
    await list.reload()
  } catch (e) {
    toast.error(e)
  }
}

onMounted(() => {
  list.load()
  loadForm()
})
</script>
