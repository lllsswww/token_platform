<template>
  <section class="auth-card">
    <div class="brand-block auth-brand">
      <div class="brand-mark">T</div>
      <div>
        <div class="brand">Token 运营平台</div>
        <div class="brand-sub">管理端登录 · 与网关 sk- Key 分开</div>
      </div>
    </div>
    <p class="lead">用账号密码进入控制面。试调用仍需单独填写签发的 Key。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <form @submit.prevent="submit">
      <div>
        <label>账号</label>
        <input v-model="name" required autocomplete="username" placeholder="admin" />
      </div>
      <div style="margin-top: 12px;">
        <label>密码</label>
        <input v-model="password" type="password" required autocomplete="current-password" placeholder="至少 6 位" />
      </div>
      <div class="actions" style="margin-top: 18px;">
        <button class="btn" type="submit" :disabled="saving" style="width:100%;">{{ saving ? '登录中…' : '登录' }}</button>
      </div>
    </form>
  </section>
</template>

<script setup>
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { applyIdentity, hasAny } from '../auth'
import { firstAllowedPath } from '../ui-registry'

const route = useRoute()
const router = useRouter()
const name = ref('admin')
const password = ref('')
const error = ref('')
const saving = ref(false)

async function submit() {
  saving.value = true
  error.value = ''
  try {
    const data = await api.login({ name: name.value, password: password.value })
    applyIdentity(data)
    const dest = typeof route.query.redirect === 'string' && route.query.redirect.startsWith('/')
      ? route.query.redirect
      : firstAllowedPath(hasAny)
    router.replace(dest)
  } catch (e) {
    error.value = e.message === 'invalid credentials' ? '账号或密码不正确' : e.message
  } finally {
    saving.value = false
  }
}
</script>
