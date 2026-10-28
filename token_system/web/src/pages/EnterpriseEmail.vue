<template>
  <section class="card">
    <p class="lead tight">绑定当前企业已验证域名下的邮箱。未绑定不影响登录、看用量和签发自己的 Key。提交后、验证码通过之前，充值会被拦住；验证通过后恢复。已经验证过的地址，在新验证码通过之前仍然可用。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <p v-if="currentEmail">当前邮箱：<span class="mono">{{ currentEmail }}</span> <span class="tiny muted">{{ statusText }}</span></p>
    <p v-else>当前邮箱：未绑定</p>
    <form class="field-stack" @submit.prevent="submit">
      <div>
        <label for="enterprise-email">企业邮箱</label>
        <input id="enterprise-email" v-model="email" type="email" required placeholder="name@company.com" />
      </div>
      <button class="btn" type="submit" :disabled="saving">{{ saving ? '提交中…' : '发送验证码' }}</button>
    </form>
    <form v-if="awaitingCode" class="field-stack" @submit.prevent="verify">
      <div>
        <label for="email-code">验证码</label>
        <input id="email-code" v-model="code" required autocomplete="one-time-code" placeholder="粘贴验证码" />
      </div>
      <p v-if="devCode" class="muted tiny">开发环境验证码 {{ devCode }}</p>
      <p v-if="pending" class="muted tiny">新邮箱验证通过前，已验证地址保持不变。上一封验证码不能再使用。</p>
      <button class="btn" type="submit" :disabled="saving">验证</button>
    </form>
  </section>
</template>

<script setup>
import { computed, ref } from 'vue'
import { api } from '../api'
import { applyIdentity, session } from '../auth'

const email = ref(session.user?.email || '')
const code = ref('')
const devCode = ref('')
const awaitingCode = ref(false)
const pending = ref(false)
const error = ref('')
const notice = ref('')
const saving = ref(false)

const currentEmail = computed(() => session.user?.email || '')
const statusText = computed(() => {
  const status = session.user?.email_status
  if (status === 'verified') return '已验证'
  if (status === 'unverified') return '未验证，充值会被拦住'
  if (status === 'unbound') return '未绑定'
  return status || ''
})

function explain(e) {
  if (e.code === 'ENTERPRISE_EMAIL_DENIED') return '个人账号不能绑定企业邮箱'
  if (e.code === 'ENTERPRISE_DOMAIN') return '请主账号先在账号页登记并验证本企业的邮箱域'
  if (e.code === 'EMAIL_TAKEN') return '这个邮箱已被其他账号使用'
  if (e.message === 'invalid email') return '请填写有效邮箱'
  if (e.message === 'invalid token') return '验证码不正确或已失效'
  return e.message
}

async function refreshMe() {
  applyIdentity(await api.me())
}

async function submit() {
  saving.value = true
  error.value = ''
  notice.value = ''
  devCode.value = ''
  try {
    const data = await api.bindEnterpriseEmail(email.value.trim())
    pending.value = data.pending === true
    awaitingCode.value = true
    if (data.verify_token) devCode.value = data.verify_token
    notice.value = pending.value
      ? '验证码已发出。通过之前，当前已验证邮箱保持可用。'
      : '验证码已发出。通过之前不能充值。'
    await refreshMe()
  } catch (e) {
    error.value = explain(e)
  } finally {
    saving.value = false
  }
}

async function verify() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    await api.verifyEmail(code.value.trim())
    code.value = ''
    awaitingCode.value = false
    pending.value = false
    devCode.value = ''
    await refreshMe()
    email.value = session.user?.email || email.value
    notice.value = '企业邮箱已验证'
  } catch (e) {
    error.value = explain(e)
  } finally {
    saving.value = false
  }
}
</script>
