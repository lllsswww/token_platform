<template>
  <section class="auth-stage">
    <div class="auth-aside">
      <p class="eyebrow">控制面</p>
      <h1>把每一次请求关进闸门</h1>
      <p class="lead">鉴权、限流、配额、校验、审核，再转发。账号进控制面；网关仍只认签发的 Key。</p>
      <ol class="auth-steps">
        <li>鉴权</li>
        <li>限流</li>
        <li>配额</li>
        <li>校验</li>
        <li>审核</li>
        <li>转发</li>
      </ol>
    </div>
    <section class="auth-card">
      <div class="brand-block auth-brand">
        <div class="brand-mark" aria-hidden="true">T</div>
        <div>
          <div class="brand">Token 运营平台</div>
          <div class="brand-sub">管理端登录 · 与网关 sk- Key 分开</div>
        </div>
      </div>
      <p class="eyebrow">登录</p>
      <p class="lead">账号进控制面。试调用仍需单独填写签发的 Key。企业登录后菜单只认能力码，不认 IdP 组名。</p>
      <div v-if="error" class="alert err">{{ error }}</div>
      <form v-if="showPassword" class="field-stack" @submit.prevent="submit">
        <div>
          <label>账号</label>
          <input v-model="name" required autocomplete="username" placeholder="请输入账号" />
        </div>
        <div>
          <label>密码</label>
          <input v-model="password" type="password" required autocomplete="current-password" placeholder="至少 6 位" />
        </div>
        <button class="btn btn-cta" type="submit" :disabled="saving">
          <span>{{ saving ? '登录中…' : '登录' }}</span>
          <span class="btn-ico" aria-hidden="true">
            <svg width="16" height="16" viewBox="0 0 16 16" fill="none">
              <path d="M3 8h10M9 4l4 4-4 4" stroke="currentColor" stroke-width="1.2" stroke-linecap="round" stroke-linejoin="round"/>
            </svg>
          </span>
        </button>
      </form>
      <div v-if="oidcItems.length" class="auth-sso">
        <p v-if="showPassword" class="muted tiny auth-sso-or">或</p>
        <a
          v-for="idp in oidcItems"
          :key="idp.id"
          class="btn secondary btn-cta"
          :href="ssoHref(idp.id)"
        >企业登录{{ oidcItems.length > 1 ? ' · ' + idp.name : '' }}</a>
      </div>
    </section>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { applyIdentity } from '../auth'

const route = useRoute()
const router = useRouter()
const name = ref('')
const password = ref('')
const error = ref('')
const saving = ref(false)
const localEnabled = ref(true)
const idps = ref([])

const oidcItems = computed(() => (idps.value || []).filter((i) => i.type === 'oidc'))
const hasLdap = computed(() => (idps.value || []).some((i) => i.type === 'ldap'))
const showPassword = computed(() => localEnabled.value || hasLdap.value)

function ssoHref(id) {
  const redirect = typeof route.query.redirect === 'string' && route.query.redirect.startsWith('/')
    ? route.query.redirect
    : '/home'
  return `/api/v1/auth/sso/start?idp_id=${encodeURIComponent(id)}&redirect=${encodeURIComponent(redirect)}`
}

async function submit() {
  saving.value = true
  error.value = ''
  try {
    const data = await api.login({ name: name.value, password: password.value })
    applyIdentity(data)
    const dest = typeof route.query.redirect === 'string' && route.query.redirect.startsWith('/')
      ? route.query.redirect
      : '/home'
    router.replace(dest)
  } catch (e) {
    error.value = e.message === 'invalid credentials' ? '账号或密码不正确' : e.message
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  if (route.query.error === 'sso') {
    error.value = '企业登录失败'
  }
  try {
    const data = await api.authMethods()
    localEnabled.value = data.local_enabled !== false
    idps.value = data.items || []
  } catch {
    localEnabled.value = true
    idps.value = []
  }
})
</script>
