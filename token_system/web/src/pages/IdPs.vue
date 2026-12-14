<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>

    <div class="toolbar">
      <Can cap="iam.idp.write">
        <button class="btn" type="button" @click="startCreate">新建认证源</button>
      </Can>
    </div>

    <DraftFormModal
      :track="record"
      :open="editing"
      :title="form.id ? '编辑认证源' : '新建认证源'"
      subtitle="配置 OIDC 或 LDAP 与组到角色的映射；首次 SSO 登录按映射赋角色。"
      label="认证源"
      wide
      :dirty="recordDirty"
      :resumed="formResumed"
      secret-note
    >
    <form class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>名称</label>
          <input v-model="form.name" required placeholder="公司 IdP" />
        </div>
        <div>
          <label>类型</label>
          <select v-model="form.type">
            <option value="oidc">OIDC</option>
            <option value="ldap">LDAP</option>
          </select>
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="enabled">启用</option>
            <option value="disabled">停用</option>
          </select>
        </div>
        <div v-if="form.type === 'oidc'">
          <label>Issuer</label>
          <input v-model="form.issuer" required placeholder="https://idp.example.com" />
        </div>
        <div v-if="form.type === 'oidc'">
          <label>Client ID</label>
          <input v-model="form.client_id" required placeholder="token-ops" />
        </div>
        <div v-if="form.type === 'oidc'">
          <label>Client Secret{{ form.id ? '（留空则不修改）' : '' }}</label>
          <input v-model="form.client_secret" :required="!form.id" type="password" autocomplete="new-password" placeholder="密钥走 credential_ref" />
        </div>
        <div v-if="form.type === 'oidc'" style="grid-column: 1 / -1;">
          <label>回调地址 redirect_uri</label>
          <input v-model="form.redirect_uri" placeholder="http://127.0.0.1:5173/api/v1/auth/sso/callback" />
        </div>
        <div>
          <label>默认角色 code</label>
          <select v-model="form.default_role_code">
            <option value="">（未命中组时拒绝登录）</option>
            <option v-for="r in roles" :key="r.code" :value="r.code">{{ r.name }} · {{ r.code }}</option>
          </select>
        </div>
        <div v-if="form.type === 'ldap'" style="grid-column: 1 / -1;">
          <label>LDAP Host</label>
          <input v-model="form.host" placeholder="ldap.example.com:389" />
        </div>
        <div v-if="form.type === 'ldap'" style="grid-column: 1 / -1;">
          <label>Bind DN 模板</label>
          <input v-model="form.bind_dn_template" placeholder="uid={username},ou=people,dc=example,dc=com" />
        </div>
        <div v-if="form.type === 'oidc'">
          <label class="check">
            <input v-model="form.federated_logout" type="checkbox" />
            退出时结束 IdP 会话
          </label>
        </div>
      </div>
      <div style="margin-top: 14px;">
        <label>组 → 角色映射</label>
        <p class="muted tiny">IdP 的 group 命中后绑定对应 admin_role。未命中用上面的默认角色。首次登录才写入，禁止在代码里写死 platform_admin。</p>
        <div v-for="(m, i) in form.role_maps" :key="i" class="bind-row">
          <input v-model="m.external_group" placeholder="external group" />
          <select v-model="m.role_code">
            <option value="">平台角色</option>
            <option v-for="r in roles" :key="r.code" :value="r.code">{{ r.name }}</option>
          </select>
          <button class="btn link" type="button" @click="form.role_maps.splice(i, 1)">移除</button>
        </div>
        <button class="btn secondary btn-sm" type="button" @click="form.role_maps.push({ external_group: '', role_code: '' })">添加映射</button>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>
    </DraftFormModal>

    <table>
      <thead>
        <tr>
          <th>名称</th>
          <th>类型</th>
          <th>Issuer / Host</th>
          <th>状态</th>
          <th>映射</th>
          <th v-if="canWrite">操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="items.length === 0">
          <td :colspan="canWrite ? 6 : 5" class="muted">还没有认证源。开启 AUTH_TEST_IDP 会自动登记一个测试 IdP。</td>
        </tr>
        <tr v-for="item in items" :key="item.id">
          <td>{{ item.name }}</td>
          <td class="mono">{{ item.type }}</td>
          <td class="mono muted tiny">{{ item.issuer || extraHost(item) || '—' }}</td>
          <td><span class="badge" :class="item.status === 'enabled' ? 'on' : 'off'">{{ item.status === 'enabled' ? '启用' : '停用' }}</span></td>
          <td class="muted tiny">{{ mapText(item.role_maps) }}</td>
          <td v-if="canWrite">
            <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
            <button class="btn link" type="button" @click="remove(item)">删除</button>
          </td>
        </tr>
      </tbody>
    </table>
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
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask: askConfirm } = useConfirm()
const toast = useToast()

const items = ref([])
const roles = ref([])
const error = ref('')
const editing = ref(false)
const saving = ref(false)
const canWrite = computed(() => hasCap('iam.idp.write'))
const form = reactive(emptyForm())
const pageDraft = useDraftPage('idps')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'idp',
  open: editing,
  slot: () => (form.id ? `idp:${form.id}` : 'idp:new'),
  payload: () => ({
    id: form.id,
    name: form.name,
    type: form.type,
    issuer: form.issuer,
    client_id: form.client_id,
    client_secret: form.client_secret,
    status: form.status,
    redirect_uri: form.redirect_uri,
    default_role_code: form.default_role_code,
    federated_logout: form.federated_logout,
    host: form.host,
    bind_dn_template: form.bind_dn_template,
    role_maps: form.role_maps.map((m) => ({ ...m })),
  }),
  title: () => (form.id ? '编辑认证源' : '新建认证源'),
  hint: () => form.name || '',
  secret: true,
  apply(payload) {
    Object.assign(form, emptyForm(), payload, { client_secret: '' })
    if (!Array.isArray(form.role_maps)) form.role_maps = []
  },
})
const recordDirty = record.dirty

function emptyForm() {
  return {
    id: null,
    name: '',
    type: 'oidc',
    issuer: '',
    client_id: '',
    client_secret: '',
    status: 'enabled',
    redirect_uri: 'http://127.0.0.1:5173/api/v1/auth/sso/callback',
    default_role_code: 'ops_readonly',
    federated_logout: true,
    host: '',
    bind_dn_template: '',
    role_maps: [],
  }
}

function parseExtra(item) {
  const extra = item?.extra || {}
  return typeof extra === 'object' ? extra : {}
}

function extraHost(item) {
  return parseExtra(item).host || ''
}

function mapText(list) {
  if (!list || !list.length) return '—'
  return list.map((m) => `${m.external_group} → ${m.role_code}`).join('、')
}

async function load() {
  error.value = ''
  const [idps, rs] = await Promise.all([api.listIdPs(), api.listRoles()])
  items.value = idps.items || []
  roles.value = rs.items || []
}

function startCreate() {
  record.openFresh(() => {
    Object.assign(form, emptyForm())
  })
}

function startEdit(item) {
  record.openFresh(() => {
    const extra = parseExtra(item)
    Object.assign(form, emptyForm(), {
      id: item.id,
      name: item.name,
      type: item.type,
      issuer: item.issuer || '',
      client_id: item.client_id || '',
      client_secret: '',
      status: item.status || 'enabled',
      redirect_uri: extra.redirect_uri || '',
      default_role_code: extra.default_role_code || '',
      federated_logout: !!extra.federated_logout,
      host: extra.host || '',
      bind_dn_template: extra.bind_dn_template || '',
      role_maps: (item.role_maps || []).map((m) => ({
        external_group: m.external_group,
        role_code: m.role_code,
      })),
    })
  })
}

function extraPayload() {
  const extra = {
    default_role_code: form.default_role_code,
    redirect_uri: form.redirect_uri,
    federated_logout: !!form.federated_logout,
    group_claim: 'groups',
  }
  if (form.type === 'ldap') {
    extra.host = form.host
    extra.bind_dn_template = form.bind_dn_template
  }
  return extra
}

async function save() {
  saving.value = true
  try {
    const body = {
      name: form.name,
      type: form.type,
      issuer: form.issuer,
      client_id: form.client_id,
      client_secret: form.client_secret,
      status: form.status,
      extra: extraPayload(),
      role_maps: form.role_maps.filter((m) => m.external_group && m.role_code),
    }
    if (form.id) await api.updateIdP(form.id, body)
    else await api.createIdP(body)
    record.settle()
    editing.value = false
    toast.success('已保存。首次 SSO 登录按映射表赋角色，重新登录后菜单按能力码变化。')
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
    title: '删除认证源',
    message: `删除认证源「${item.name}」。`,
    impact: ['该认证源的外部组到角色的映射一并删除，不能撤销', '之后无法再用它登录'],
    expect: String(item.name),
    confirmText: '确认删除',
  })
  if (!ok) return
  try {
    await api.deleteIdP(item.id)
    await load()
  } catch (e) {
    toast.error(e)
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
