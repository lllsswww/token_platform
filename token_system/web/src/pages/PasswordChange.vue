<template>
  <section class="auth-stage">
    <div class="auth-aside">
      <p class="eyebrow">客户门户</p>
      <h1>先改掉初始密码</h1>
      <p class="lead">这是管理员创建的账号。改密之前不能进入业务页，也不能用分配给你的 API Key 调用。</p>
    </div>
    <section class="auth-card">
      <div class="brand-block auth-brand">
        <div class="brand-mark" aria-hidden="true">T</div>
        <div>
          <div class="brand">Token 运营平台</div>
          <div class="brand-sub">修改密码</div>
        </div>
      </div>
      <h2 class="auth-title">设置你自己的密码</h2>
      <p class="auth-lead">当前密码是管理员交给你的初始密码。新密码至少 6 位，且不能和当前密码相同。</p>
      <div v-if="error" class="alert err">{{ error }}</div>
      <form class="field-stack" @submit.prevent="submit">
        <div>
          <label for="current-password">当前密码</label>
          <input id="current-password" v-model="currentPassword" type="password" required autocomplete="current-password" />
        </div>
        <div>
          <label for="new-password">新密码</label>
          <input id="new-password" v-model="nextPassword" type="password" required minlength="6" autocomplete="new-password" placeholder="至少 6 位" />
        </div>
        <div>
          <label for="new-password-2">再次输入新密码</label>
          <input id="new-password-2" v-model="confirmPassword" type="password" required minlength="6" autocomplete="new-password" />
        </div>
        <button class="btn btn-cta" type="submit" :disabled="saving">
          <span>{{ saving ? '提交中…' : (session.mustChangePassword ? '保存并返回登录' : '保存') }}</span>
        </button>
      </form>
      <p class="auth-foot">
        <button type="button" class="auth-link" @click="onLogout">退出登录</button>
      </p>
    </section>
  </section>
</template>

<script setup>
import { ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { applyIdentity, clearSession, loginPath, session } from '../auth'

const router = useRouter()
const currentPassword = ref('')
const nextPassword = ref('')
const confirmPassword = ref('')
const error = ref('')
const saving = ref(false)

function explain(e) {
  if (e.message === 'invalid credentials') return '当前密码不正确'
  if (e.message === 'new password must differ') return '新密码不能和当前密码相同'
  if (e.message === 'password must be at least 6 characters') return '新密码至少 6 位'
  if (e.message === 'password must be at most 72 bytes') return '新密码不能超过 72 字节'
  return e.message
}

async function submit() {
  error.value = ''
  if (nextPassword.value !== confirmPassword.value) {
    error.value = '两次输入的新密码不一致'
    return
  }
  saving.value = true
  try {
    const data = await api.changePassword({
      current_password: currentPassword.value,
      new_password: nextPassword.value,
    })
    currentPassword.value = ''
    nextPassword.value = ''
    confirmPassword.value = ''
    if (data?.logged_out) {
      clearSession()
      session.loaded = true
      router.replace({ path: loginPath(), query: { notice: 'updated' } })
      return
    }
    applyIdentity(data)
    router.replace('/home')
  } catch (e) {
    error.value = explain(e)
  } finally {
    saving.value = false
  }
}

async function onLogout() {
  try {
    await api.logout()
  } catch {
    /* cookie may already be gone */
  }
  clearSession()
  router.replace(loginPath())
}
</script>
