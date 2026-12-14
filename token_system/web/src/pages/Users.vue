<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div v-if="temp" class="alert ok">
      <span>
        「{{ temp.name }}」的临时口令：<strong class="mono">{{ temp.password }}</strong>。只显示这一次，请用安全的方式交给本人。{{ temp.forced ? '对方下次登录必须先改密。' : '这是客户账号，不会强制改密，请提醒对方登录后自行修改。' }}
      </span>
      <button class="btn link" type="button" @click="temp = null">已记下，关闭</button>
    </div>

    <DataTable
      :columns="columns"
      v-bind="list.bind"
      row-key="id"
      search-placeholder="搜索账号、邮箱、姓名或手机"
      empty-text="还没有用户"
      @page="list.goPage"
      @sort="list.sortBy"
      @search="list.search"
      @retry="list.reload"
    >
      <template #toolbar>
        <Can cap="iam.write">
          <button class="btn" type="button" @click="startCreate">新建用户</button>
        </Can>
      </template>

      <template #above>
        <DraftFormModal
          :track="record"
          :open="editing"
          :title="form.id ? '编辑用户' : '新建用户'"
          subtitle="角色决定登录后能进哪些菜单。平台角色和租户绑定不要放在同一个账号上。"
          label="用户"
          wide
          :dirty="recordDirty"
          :resumed="formResumed"
          :secret-note="recordSecret"
        >
        <form class="inset-form" @submit.prevent="save">
          <div class="grid2">
            <div>
              <label>账号</label>
              <input v-model="form.name" required placeholder="ops" />
            </div>
            <div>
              <label>状态</label>
              <select v-model="form.status">
                <option value="active">启用</option>
                <option value="disabled">停用</option>
              </select>
            </div>
            <div>
              <label>密码{{ form.id ? '（留空则不修改）' : '' }}</label>
              <input
                v-if="!form.source || form.source === 'local'"
                v-model="form.password"
                :required="!form.id"
                type="password"
                autocomplete="new-password"
                minlength="6"
              />
              <p v-else class="muted tiny">企业身份源用户，不能改 IdP 密码。</p>
            </div>
          </div>
          <div style="margin-top: 14px;">
            <label>平台角色</label>
            <p class="muted tiny">决定登录后能进哪些菜单。平台运营勾「平台管理员」或「运维只读」，不要再绑租户。</p>
            <div class="check-grid">
              <label v-for="r in roles" :key="r.id" class="check role-check">
                <input v-model="form.role_ids" type="checkbox" :value="r.id" />
                <span>
                  <strong>{{ r.name }}</strong>
                  <span class="mono muted"> {{ r.code }}</span>
                  <span class="muted tiny" style="display:block;">{{ hintFor(r.code).summary }}</span>
                </span>
              </label>
            </div>
          </div>
          <div style="margin-top: 14px;">
            <label>租户绑定</label>
            <p class="muted tiny">只给客户账号用。已有平台角色时不要再填。绑到已有租户即归入该主账号，选「主账号」或「子账号」，不会另开计费账户。</p>
            <div v-for="(b, i) in form.bindings" :key="i" class="bind-row">
              <TenantSelect v-model="b.tenant_id" :tenants="tenants" number placeholder="选择租户" />
              <select v-model="b.role_code">
                <option value="">租户内角色</option>
                <optgroup label="租户内（推荐）">
                  <option v-for="r in tenantRoles" :key="r.code" :value="r.code">{{ r.name }}</option>
                </optgroup>
                <optgroup v-if="otherRoles.length" label="其他（一般不要选）">
                  <option v-for="r in otherRoles" :key="r.code" :value="r.code">{{ r.name }}</option>
                </optgroup>
              </select>
              <label class="check">
                <input v-model="b.is_default" type="checkbox" />
                默认
              </label>
              <select v-model="b.status">
                <option value="active">active</option>
                <option value="disabled">disabled</option>
              </select>
              <button class="btn link" type="button" @click="form.bindings.splice(i, 1)">移除</button>
            </div>
            <button class="btn secondary btn-sm" type="button" @click="addBind">添加绑定</button>
          </div>
          <div class="actions" style="margin-top: 14px;">
            <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
            <button class="btn" type="submit" :disabled="saving">保存</button>
          </div>
        </form>
        </DraftFormModal>
      </template>

      <template #cell-email="{ row: item }">
        <span class="muted">{{ item.email || '—' }} <span v-if="item.email_status" class="tiny">{{ emailStatusLabel(item.email_status) }}</span></span>
      </template>
      <template #cell-source="{ row: item }"><span class="muted">{{ sourceLabel(item.source) }}</span></template>
      <template #cell-status="{ row: item }">
        <span class="badge" :class="item.status === 'active' ? 'on' : 'off'">{{ item.status === 'active' ? '启用' : '停用' }}</span>
      </template>
      <template #cell-roles="{ row: item }">
        <span class="muted">{{ (item.roles || []).map((r) => r.name || r.code).join('、') || '—' }}</span>
      </template>
      <template #cell-bindings="{ row: item }"><span class="muted">{{ bindText(item.bindings) }}</span></template>
      <template #cell-actions="{ row: item }">
        <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
        <template v-if="item.id !== session.user?.id">
          <button v-if="!item.source || item.source === 'local'" class="btn link" type="button" :disabled="busyId === item.id" @click="resetPassword(item)">重置口令</button>
          <button class="btn link" type="button" :disabled="busyId === item.id" @click="forceLogout(item)">强制下线</button>
        </template>
      </template>
    </DataTable>
    <Can cap="member.read">
      <h2 class="section-label">主账号下的账号</h2>
      <div class="toolbar">
        <TenantSelect v-model="memberTenant" :tenants="tenants" number placeholder="选择企业" @change="loadMembers" />
      </div>
      <table class="data">
        <thead><tr><th>邮箱</th><th>账号</th><th>绑定</th></tr></thead>
        <tbody>
          <tr v-for="m in members" :key="m.user_id">
            <td>{{ m.email || '未绑定' }}</td>
            <td>{{ accountKindLabel(m.account_kind, m.role_code) }}</td>
            <td>{{ m.status }}</td>
          </tr>
          <tr v-if="memberTenant && !members.length"><td colspan="3" class="muted">这个主账号下还没有子账号</td></tr>
        </tbody>
      </table>
    </Can>
    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import { useConfirm } from '../composables/useConfirm'
import { accountKindLabel, hintFor, isTenantPreset } from '../role-hints'
import TenantSelect from '../components/TenantSelect.vue'
import DataTable from '../components/DataTable.vue'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import { usePagedList } from '../composables/usePagedList'

// server-paged; q searches account, email, display name and phone
const list = usePagedList((params) => api.listUsers(params))
const members = ref([])
const memberTenant = ref(0)
const roles = ref([])
const tenants = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const busyId = ref(0)
// the generated temporary password, shown once after a reset
const temp = ref(null)
const { ask: askConfirm } = useConfirm()
const canWrite = computed(() => hasCap('iam.write'))
const columns = computed(() => [
  { key: 'name', title: '账号', sortable: true },
  { key: 'email', title: '邮箱', optional: true },
  { key: 'source', title: '来源', optional: true },
  { key: 'status', title: '状态', sortable: true },
  { key: 'roles', title: '角色' },
  { key: 'bindings', title: '租户绑定', optional: true },
  ...(canWrite.value ? [{ key: 'actions', title: '操作' }] : []),
])
const form = reactive(emptyForm())
const pageDraft = useDraftPage('users')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'user',
  open: editing,
  slot: () => (form.id ? `user:${form.id}` : 'user:new'),
  payload: () => ({
    id: form.id,
    name: form.name,
    password: form.password,
    status: form.status,
    source: form.source,
    role_ids: [...form.role_ids],
    bindings: form.bindings.map((b) => ({ ...b })),
  }),
  title: () => (form.id ? '编辑用户' : '新建用户'),
  hint: () => form.name || '',
  secret: () => !form.source || form.source === 'local',
  apply(payload) {
    Object.assign(form, emptyForm(), payload, { password: '' })
    if (!Array.isArray(form.role_ids)) form.role_ids = []
    if (!Array.isArray(form.bindings)) form.bindings = []
  },
})
const recordDirty = record.dirty
const recordSecret = record.secret

function emptyForm() {
  return { id: null, name: '', password: '', status: 'active', source: 'local', role_ids: [], bindings: [] }
}

function emailStatusLabel(status) {
  if (status === 'verified') return '已验证'
  if (status === 'unverified') return '未验证'
  if (status === 'unbound') return '未绑定'
  return status
}

function sourceLabel(src) {
  if (src === 'oidc') return 'OIDC'
  if (src === 'ldap') return 'LDAP'
  return '本地'
}

const tenantRoles = computed(() => roles.value.filter((r) => isTenantPreset(r.code)))
const otherRoles = computed(() => roles.value.filter((r) => !isTenantPreset(r.code)))

function bindText(list) {
  if (!list || !list.length) return '—'
  return list.map((b) => {
    const role = roles.value.find((r) => r.code === b.role_code)
    return `${b.tenant_name} / ${role?.name || b.role_code}`
  }).join('、')
}

async function loadMembers() {
  members.value = []
  if (!memberTenant.value || !hasCap('member.read')) return
  try {
    const data = await api.listMembers(memberTenant.value)
    members.value = data.items || []
  } catch (e) {
    error.value = e.message
  }
}

// Roles feed the edit form and the binding column. The tenant box searches
// on its own, so this page does not download every tenant. The user table
// itself is the paged list.
async function loadAux() {
  error.value = ''
  const rs = await api.listRoles()
  roles.value = rs.items || []
}

function startCreate() {
  notice.value = ''
  record.openFresh(() => Object.assign(form, emptyForm()))
}

function startEdit(item) {
  notice.value = ''
  record.openFresh(() => Object.assign(form, {
    id: item.id,
    name: item.name,
    password: '',
    status: item.status,
    source: item.source || 'local',
    role_ids: (item.roles || []).map((r) => r.id),
    bindings: (item.bindings || []).map((b) => ({
      tenant_id: b.tenant_id,
      role_code: b.role_code,
      is_default: !!b.is_default,
      status: b.status || 'active',
    })),
  }))
}

function addBind() {
  form.bindings.push({ tenant_id: 0, role_code: 'tenant_user', is_default: form.bindings.length === 0, status: 'active' })
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const body = {
      name: form.name,
      password: form.password,
      status: form.status,
      role_ids: form.role_ids,
      bindings: form.bindings.filter((b) => b.tenant_id && b.role_code),
    }
    const changedPassword = !!form.password
    const ownAccount = form.id && form.id === session.user?.id
    if (form.id) await api.updateUser(form.id, body)
    else await api.createUser(body)
    record.settle()
    editing.value = false
    notice.value = '已保存。对方重新登录后菜单按新能力变化。'
    if (changedPassword && !ownAccount) {
      notice.value += '口令已作为临时口令设置：该用户所有登录已退出，平台账号下次登录必须先改密。'
    }
    await list.reload()
  } catch (e) {
    error.value = e.message === 'mixed identity'
      ? '平台角色不能和租户绑定放在同一个账号上。请拆成两个账号后再保存。'
      : e.message
  } finally {
    saving.value = false
  }
}

async function resetPassword(item) {
  const ok = await askConfirm({
    level: 'caution',
    title: '重置口令',
    message: `为「${item.name}」生成一个临时口令。`,
    impact: ['对方在所有设备上的登录会立刻退出', '原口令马上失效', '平台账号下次登录必须先改密；客户账号不强制改密'],
    confirmText: '确认重置',
  })
  if (!ok) return
  busyId.value = item.id
  error.value = ''
  notice.value = ''
  temp.value = null
  try {
    const res = await api.resetUserPassword(item.id, {})
    if (res?.temp_password) temp.value = { name: item.name, password: res.temp_password, forced: !!res.forced_change }
    else notice.value = `「${item.name}」的口令已重置。`
  } catch (e) {
    if (!e.cancelled) error.value = e.message
  } finally {
    busyId.value = 0
  }
}

async function forceLogout(item) {
  const ok = await askConfirm({
    level: 'caution',
    title: '强制下线',
    message: `让「${item.name}」在所有设备上退出登录。`,
    impact: ['对方正在进行的页面操作会中断，需要重新登录', '不会改动口令和权限'],
    confirmText: '确认下线',
  })
  if (!ok) return
  busyId.value = item.id
  error.value = ''
  notice.value = ''
  try {
    await api.forceLogoutUser(item.id)
    notice.value = `「${item.name}」已被强制下线。`
  } catch (e) {
    if (!e.cancelled) error.value = e.message
  } finally {
    busyId.value = 0
  }
}

onMounted(async () => {
  list.load()
  try { await loadAux() } catch (e) { error.value = e.message }
})
</script>
