<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <p class="lead tight">本租户是主账号。在这里创建的子账号共用本主账号的数据范围、权限边界和账单，不会单独开户。</p>
    <div class="toolbar">
      <Can cap="member.write">
        <button class="btn" type="button" @click="showCreate = !showCreate">创建子账号</button>
        <button class="btn secondary" type="button" @click="showInvite = !showInvite">邀请员工</button>
        <button class="btn secondary" type="button" @click="showDomain = !showDomain">登记邮箱域</button>
      </Can>
    </div>
    <form v-if="showCreate" class="inset-form field-stack" @submit.prevent="createSub">
      <div>
        <label>显示名</label>
        <input v-model="subName" maxlength="128" placeholder="例如 财务-林夏，可空" />
      </div>
      <div>
        <label>登录邮箱</label>
        <input v-model="subEmail" type="email" required placeholder="staff@example.com" />
      </div>
      <div>
        <label>初始密码</label>
        <input v-model="subPassword" type="password" required minlength="6" autocomplete="new-password" placeholder="至少 6 位" />
      </div>
      <p class="muted tiny">子账号用这个邮箱在客户门户登录。用量和账单记在本主账号上。</p>
      <button class="btn" type="submit" :disabled="saving">创建</button>
    </form>
    <form v-if="showInvite" class="inset-form field-stack" @submit.prevent="invite">
      <div>
        <label>员工邮箱</label>
        <input v-model="inviteEmail" type="email" required placeholder="staff@example.com" />
      </div>
      <button class="btn" type="submit" :disabled="saving">发送邀请</button>
    </form>
    <form v-if="showDomain" class="inset-form field-stack" @submit.prevent="addDomain">
      <div>
        <label>企业邮箱域</label>
        <input v-model="domain" required placeholder="example.com" />
      </div>
      <div v-if="domainToken">
        <label>验证码</label>
        <input v-model="domainToken" required />
      </div>
      <div class="actions">
        <button class="btn" type="submit" :disabled="saving">{{ domainToken ? '验证域名' : '登记' }}</button>
      </div>
    </form>
    <h2 class="section-label">邮箱域</h2>
    <table class="data">
      <thead><tr><th>域名</th><th>状态</th></tr></thead>
      <tbody>
        <tr v-for="d in domains" :key="d.id">
          <td class="mono">{{ d.domain }}</td>
          <td>{{ d.status === 'verified' ? '已验证' : '待验证' }}</td>
        </tr>
        <tr v-if="!domains.length"><td colspan="2" class="muted">还没有邮箱域</td></tr>
      </tbody>
    </table>
    <h2 class="section-label">账号</h2>
    <table class="data">
      <thead><tr><th>邮箱</th><th>账号</th><th>绑定</th><th v-if="canWrite"></th></tr></thead>
      <tbody>
        <tr v-for="m in members" :key="m.user_id">
          <td>
            <div>{{ m.email }}</div>
            <div v-if="m.display_name" class="muted tiny">{{ m.display_name }}</div>
          </td>
          <td>{{ accountKindLabel(m.account_kind, m.role_code) }}</td>
          <td>{{ statusText(m.status) }}</td>
          <td v-if="canWrite">
            <template v-if="m.account_kind === 'sub' && m.user_id !== selfId">
              <button v-if="m.status !== 'active'" class="btn link" type="button" @click="setStatus(m, 'active')">启用</button>
              <button v-if="m.status === 'active'" class="btn link" type="button" @click="setStatus(m, 'disabled')">停用</button>
            </template>
          </td>
        </tr>
        <tr v-if="!members.length"><td colspan="4" class="muted">还没有账号</td></tr>
      </tbody>
    </table>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import { accountKindLabel } from '../role-hints'

const members = ref([])
const domains = ref([])
const error = ref('')
const notice = ref('')
const saving = ref(false)
const showCreate = ref(false)
const showInvite = ref(false)
const showDomain = ref(false)
const subName = ref('')
const subEmail = ref('')
const subPassword = ref('')
const inviteEmail = ref('')
const domain = ref('')
const domainToken = ref('')
const canWrite = computed(() => hasCap('member.write'))
const selfId = computed(() => session.user?.id || 0)

function statusText(s) {
  if (s === 'active') return '启用'
  if (s === 'pending') return '待启用'
  if (s === 'disabled') return '停用'
  return s
}

async function load() {
  const [people, doms] = await Promise.all([api.listMembers(), api.listEmailDomains()])
  members.value = people.items || []
  domains.value = doms.items || []
}

async function createSub() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const data = await api.createSubAccount({
      email: subEmail.value,
      display_name: subName.value,
      password: subPassword.value,
    })
    notice.value = `已创建子账号 ${data.email || subEmail.value}。对方用这个邮箱登录，用量和账单记在本主账号。`
    subName.value = ''
    subEmail.value = ''
    subPassword.value = ''
    showCreate.value = false
    await load()
  } catch (e) {
    if (e.code === 'EMAIL_TAKEN') error.value = '这个邮箱已经注册'
    else if (e.code === 'SUB_ACCOUNT_DENIED') error.value = '个人主账号不能创建子账号'
    else if (e.code === 'MAIN_ACCOUNT_REQUIRED') error.value = '只有主账号可以创建子账号'
    else if (e.message === 'password must be at least 6 characters') error.value = '密码至少 6 位'
    else if (e.message === 'password must be at most 72 bytes') error.value = '密码不能超过 72 字节'
    else if (e.message === 'display_name is too long') error.value = '显示名不能超过 128 个字'
    else if (e.message === 'invalid email') error.value = '请填写有效邮箱'
    else error.value = e.message
  } finally {
    saving.value = false
  }
}

async function invite() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const data = await api.inviteMember({ email: inviteEmail.value })
    notice.value = data.invite ? `邀请码：${data.invite}` : '邀请已发出'
    inviteEmail.value = ''
  } catch (e) {
    error.value = e.code === 'KYC_REQUIRED' ? '企业认证通过后才能邀请' : e.message
  } finally {
    saving.value = false
  }
}

async function addDomain() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    if (domainToken.value) {
      await api.verifyEmailDomain(domainToken.value.trim())
      domainToken.value = ''
      notice.value = '邮箱域已验证'
      await load()
      return
    }
    const data = await api.createEmailDomain({ domain: domain.value })
    if (data.verify_token) domainToken.value = data.verify_token
    notice.value = data.verify_token ? '请提交验证码完成域名验证' : '已登记，请完成验证'
    await load()
  } catch (e) {
    error.value = e.code === 'KYC_REQUIRED' ? '企业认证通过后才能开放邮箱域' : (e.code === 'DOMAIN_CONFLICT' ? '这个域名已被其他企业使用' : e.message)
  } finally {
    saving.value = false
  }
}

async function setStatus(row, status) {
  error.value = ''
  try {
    await api.setMemberStatus(row.user_id, { status })
    await load()
  } catch (e) {
    error.value = e.message
  }
}

onMounted(async () => {
  try {
    await load()
  } catch (e) {
    error.value = e.message
  }
})
</script>
