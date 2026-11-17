<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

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
        <form v-if="editing" class="inset-form" @submit.prevent="save">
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
            <button class="btn secondary" type="button" @click="editing = false">取消</button>
            <button class="btn" type="submit" :disabled="saving">保存</button>
          </div>
        </form>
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
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'
import { accountKindLabel, hintFor, isTenantPreset } from '../role-hints'
import TenantSelect from '../components/TenantSelect.vue'
import DataTable from '../components/DataTable.vue'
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

// roles and tenants feed the edit form and the binding column; the user table
// itself is the paged list
async function loadAux() {
  error.value = ''
  const rs = await api.listRoles()
  roles.value = rs.items || []
  try {
    const ten = await api.listTenants()
    tenants.value = ten.items || []
  } catch {
    tenants.value = []
  }
}

function startCreate() {
  notice.value = ''
  Object.assign(form, emptyForm())
  editing.value = true
}

function startEdit(item) {
  notice.value = ''
  Object.assign(form, {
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
  })
  editing.value = true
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
    if (form.id) await api.updateUser(form.id, body)
    else await api.createUser(body)
    editing.value = false
    notice.value = '已保存。对方重新登录后菜单按新能力变化。'
    await list.reload()
  } catch (e) {
    error.value = e.message === 'mixed identity'
      ? '平台角色不能和租户绑定放在同一个账号上。请拆成两个账号后再保存。'
      : e.message
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  list.load()
  try { await loadAux() } catch (e) { error.value = e.message }
})
</script>
