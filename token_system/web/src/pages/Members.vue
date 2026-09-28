<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div class="toolbar">
      <Can cap="member.write">
        <button class="btn" type="button" @click="showInvite = !showInvite">邀请员工</button>
        <button class="btn secondary" type="button" @click="showDomain = !showDomain">登记邮箱域</button>
      </Can>
    </div>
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
    <h2 class="section-label">成员</h2>
    <table class="data">
      <thead><tr><th>邮箱</th><th>角色</th><th>绑定</th><th v-if="canWrite"></th></tr></thead>
      <tbody>
        <tr v-for="m in members" :key="m.user_id">
          <td>{{ m.email }}</td>
          <td class="muted mono">{{ m.role_code }}</td>
          <td>{{ statusText(m.status) }}</td>
          <td v-if="canWrite">
            <button v-if="m.status !== 'active' && m.user_id !== selfId" class="btn link" type="button" @click="setStatus(m, 'active')">启用</button>
            <button v-if="m.status === 'active' && m.user_id !== selfId" class="btn link" type="button" @click="setStatus(m, 'disabled')">停用</button>
          </td>
        </tr>
        <tr v-if="!members.length"><td colspan="4" class="muted">还没有成员</td></tr>
      </tbody>
    </table>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'

const members = ref([])
const domains = ref([])
const error = ref('')
const notice = ref('')
const saving = ref(false)
const showInvite = ref(false)
const showDomain = ref(false)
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
