<template>
  <section class="auth-stage">
    <div class="auth-aside">
      <p class="eyebrow">{{ portalEntry ? '客户门户' : '管理控制台' }}</p>
      <h1>{{ portalEntry ? '选购、充值、管理本企业或本人的 Key' : '把每一次请求关进闸门' }}</h1>
      <p class="lead">{{ portalEntry ? '在售商品、余额和用量都在这一侧。' : '鉴权、限流、配额、校验、审核，再转发。' }}</p>
      <ol v-if="!portalEntry" class="auth-steps">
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
          <div class="brand-sub">{{ portalEntry ? '客户门户' : '管理控制台' }}</div>
        </div>
      </div>
      <h2 class="auth-title">{{ title }}</h2>
      <p v-if="view === 'employee'" class="auth-note">企业邮箱加入后，需管理员启用才能登录。待启用时停留在此页，不会进入控制台。</p>
      <p v-if="notice" class="auth-note">{{ notice }}</p>
      <p v-if="view === 'enterprise'" class="auth-lead">认证通过前不能后付、提额、对公或开放邮箱域。</p>
      <p v-if="view === 'personal'" class="auth-lead">登录名是邮箱，显示名可以相同。</p>
      <p v-if="view === 'join'" class="auth-lead">用企业邮箱或邀请码加入；邮箱域注册后需管理员启用才能登录。</p>
      <div v-if="error" class="alert err">
        <span>{{ error }}</span>
        <button v-if="errorHint === 'help'" type="button" class="auth-link" @click="helpOpen = true">登录遇到困难</button>
        <button v-else-if="errorHint === 'login'" type="button" class="auth-link" @click="goView('login')">去登录</button>
        <button v-else-if="errorHint === 'join'" type="button" class="auth-link" @click="goView('join')">去员工加入</button>
        <span v-else-if="errorHint === 'invite'" class="auth-hint">向管理员重新要邀请</span>
      </div>

      <div v-if="view === 'register'" class="auth-choices">
        <button type="button" class="auth-choice" @click="goView('enterprise')">
          <strong>企业注册</strong>
          <span>创建企业，你成为管理员。认证通过前不能后付、提额、对公或开放邮箱域。</span>
        </button>
        <button type="button" class="auth-choice" @click="goView('personal')">
          <strong>个人注册</strong>
          <span>创建个人账号。登录名是邮箱。</span>
        </button>
      </div>

      <form v-else-if="isRegister" class="field-stack" @submit.prevent="register">
        <div v-if="view === 'enterprise'">
          <label for="tenant-name">企业名称</label>
          <input id="tenant-name" v-model="tenantName" required maxlength="128" placeholder="例如 星河科技" />
        </div>
        <div v-if="view === 'personal'">
          <label for="display-name">显示名</label>
          <input id="display-name" v-model="displayName" required maxlength="128" placeholder="例如 林夏" />
        </div>
        <div v-if="view === 'join'">
          <label for="invite">邀请码（可空）</label>
          <input id="invite" v-model="invite" autocomplete="off" placeholder="没有可留空，改用企业邮箱" />
        </div>
        <div>
          <label for="reg-email">{{ emailLabel }}</label>
          <input id="reg-email" v-model="email" type="email" required autocomplete="email" placeholder="you@example.com" />
        </div>
        <div>
          <label for="reg-password">密码</label>
          <div class="pwd-field">
            <input
              id="reg-password"
              v-model="password"
              :type="reveal ? 'text' : 'password'"
              required
              minlength="6"
              autocomplete="new-password"
              placeholder="至少 6 位"
            />
            <button type="button" class="pwd-toggle" :aria-label="reveal ? '隐藏密码' : '显示密码'" :aria-pressed="reveal" @click="reveal = !reveal">
              <PwdEye :open="reveal" />
            </button>
          </div>
        </div>
        <button class="btn btn-cta" type="submit" :disabled="saving">
          <span>{{ saving ? '提交中…' : (view === 'join' ? '加入' : '注册并进入') }}</span>
          <span class="btn-ico" aria-hidden="true"><ArrowIcon /></span>
        </button>
      </form>

      <form v-else-if="showPassword" class="field-stack" @submit.prevent="submit">
        <div>
          <label for="login-name">{{ view === 'employee' ? '邮箱' : '账号' }}</label>
          <input
            id="login-name"
            v-model="name"
            required
            :type="view === 'employee' ? 'email' : 'text'"
            :autocomplete="view === 'employee' ? 'email' : 'username'"
            :placeholder="view === 'employee' ? 'name@company.com' : (portalEntry ? '注册邮箱' : '平台账号，或邮箱')"
          />
        </div>
        <div>
          <label for="login-password">密码</label>
          <div class="pwd-field">
            <input
              id="login-password"
              v-model="password"
              :type="reveal ? 'text' : 'password'"
              required
              autocomplete="current-password"
            />
            <button type="button" class="pwd-toggle" :aria-label="reveal ? '隐藏密码' : '显示密码'" :aria-pressed="reveal" @click="reveal = !reveal">
              <PwdEye :open="reveal" />
            </button>
          </div>
        </div>
        <button class="btn btn-cta" type="submit" :disabled="saving">
          <span>{{ saving ? '登录中…' : '登录' }}</span>
          <span class="btn-ico" aria-hidden="true"><ArrowIcon /></span>
        </button>
      </form>

      <div v-if="view === 'login' && portalEntry" class="auth-subentry">
        <button type="button" class="auth-link" @click="goView('employee')">员工登录</button>
      </div>

      <div v-if="showOidc" class="auth-sso">
        <p v-if="view === 'join'" class="auth-or-label">或使用企业身份源</p>
        <p v-else-if="showPassword" class="auth-or"><span>或者</span></p>
        <a v-for="idp in oidcItems" :key="idp.id" class="btn secondary auth-idp" :href="ssoHref(idp.id)">{{ idp.name }}</a>
      </div>

      <div class="auth-foot">
        <template v-if="view === 'login' && portalEntry">
          <button type="button" class="auth-link" @click="goView('register')">没有账号？立即注册</button>
        </template>
        <template v-if="view === 'employee'">
          <button type="button" class="auth-link" @click="goView('join')">还没有员工账号？加入企业</button>
          <button type="button" class="auth-link" @click="goView('login')">主账号登录</button>
        </template>
        <template v-if="view === 'register' || view === 'enterprise' || view === 'personal'">
          <button type="button" class="auth-link" @click="goView('login')">已有账号？去登录</button>
        </template>
        <template v-if="view === 'join'">
          <button type="button" class="auth-link" @click="goView('employee')">改用员工登录</button>
          <button type="button" class="auth-link" @click="goView('login')">主账号登录</button>
        </template>
        <template v-if="view === 'login' || view === 'employee'">
          <p class="auth-quiet">刷新或重新打开页面后需要重新登录</p>
          <p v-if="!portalEntry" class="auth-quiet">忘记密码请联系平台管理员</p>
          <button v-else type="button" class="auth-link" :aria-expanded="forgotOpen" @click="forgotOpen = !forgotOpen">忘记密码</button>
          <button type="button" class="auth-link" @click="helpOpen = !helpOpen">{{ helpOpen ? '收起' : '登录遇到困难' }}</button>
        </template>
      </div>
      <div v-if="forgotOpen && portalEntry && (view === 'login' || view === 'employee')" class="auth-help">
        <p>重置链接将发到注册邮箱。</p>
      </div>
      <div v-if="helpOpen && (view === 'login' || view === 'employee')" class="auth-help">
        <p>门户使用注册邮箱。控制台使用管理员创建的账号。</p>
        <p>企业邮箱走员工加入，个人注册会拒绝已验证的企业域。</p>
        <p>员工加入后需管理员启用，启用前停留在员工登录页。</p>
        <p>调用模型使用已签发的 sk- Key，不在这个页面登录。</p>
      </div>
    </section>
  </section>
</template>

<script setup>
import { computed, defineComponent, h, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { applyIdentity } from '../auth'
import { menuVisible, pageByPath } from '../ui-registry'

const ArrowIcon = defineComponent({
  name: 'ArrowIcon',
  setup() {
    return () => h('svg', { width: 16, height: 16, viewBox: '0 0 16 16', fill: 'none' }, [
      h('path', {
        d: 'M3 8h10M9 4l4 4-4 4',
        stroke: 'currentColor',
        'stroke-width': '1.2',
        'stroke-linecap': 'round',
        'stroke-linejoin': 'round',
      }),
    ])
  },
})

const PwdEye = defineComponent({
  name: 'PwdEye',
  props: { open: { type: Boolean, default: false } },
  setup(props) {
    return () => props.open
      ? h('svg', { width: 18, height: 18, viewBox: '0 0 24 24', fill: 'none', 'aria-hidden': 'true' }, [
        h('path', { d: 'M3 3l18 18', stroke: 'currentColor', 'stroke-width': '1.6', 'stroke-linecap': 'round' }),
        h('path', {
          d: 'M10.6 6.2A11 11 0 0 1 12 6c6.5 0 10 6 10 6a18 18 0 0 1-3.1 3.7M6.2 6.8C3.6 8.5 2 12 2 12s3.5 6 10 6c1.2 0 2.4-.2 3.5-.6',
          stroke: 'currentColor',
          'stroke-width': '1.6',
          'stroke-linecap': 'round',
          'stroke-linejoin': 'round',
        }),
      ])
      : h('svg', { width: 18, height: 18, viewBox: '0 0 24 24', fill: 'none', 'aria-hidden': 'true' }, [
        h('path', { d: 'M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6S2 12 2 12Z', stroke: 'currentColor', 'stroke-width': '1.6' }),
        h('circle', { cx: '12', cy: '12', r: '2.6', stroke: 'currentColor', 'stroke-width': '1.6' }),
      ])
  },
})

const portalViews = ['login', 'employee', 'register', 'enterprise', 'personal', 'join']
const titles = {
  login: '登录账号',
  employee: '员工登录',
  register: '注册账号',
  enterprise: '企业注册',
  personal: '个人注册',
  join: '员工加入',
}

const route = useRoute()
const router = useRouter()
const name = ref('')
const tenantName = ref('')
const displayName = ref('')
const invite = ref('')
const email = ref('')
const password = ref('')
const error = ref('')
const errorCode = ref('')
const notice = ref('')
const saving = ref(false)
const reveal = ref(false)
const helpOpen = ref(false)
const forgotOpen = ref(false)
const localEnabled = ref(true)
const idps = ref([])

const portalEntry = computed(() => route.path.startsWith('/portal'))
const view = computed(() => {
  if (!portalEntry.value) return 'login'
  const raw = route.query.view
  return typeof raw === 'string' && portalViews.includes(raw) ? raw : 'login'
})
const title = computed(() => titles[view.value] || '登录账号')
const isRegister = computed(() => view.value === 'enterprise' || view.value === 'personal' || view.value === 'join')
const emailLabel = computed(() => {
  if (view.value === 'enterprise') return '管理员邮箱'
  if (view.value === 'personal') return '个人邮箱'
  return '邮箱'
})
const oidcItems = computed(() => (idps.value || []).filter((i) => i.type === 'oidc'))
const hasLdap = computed(() => (idps.value || []).some((i) => i.type === 'ldap'))
const showPassword = computed(() => (view.value === 'login' || view.value === 'employee') && (localEnabled.value || hasLdap.value))
const showOidc = computed(() => oidcItems.value.length > 0 && (view.value === 'login' || view.value === 'employee' || view.value === 'join'))
const methodsEntry = computed(() => {
  if (!portalEntry.value) return 'console'
  if (view.value === 'employee' || view.value === 'join') return 'join'
  return 'portal'
})
const errorHint = computed(() => {
  if (errorCode.value === 'credentials') return 'help'
  if (errorCode.value === 'EMAIL_TAKEN') return 'login'
  if (errorCode.value === 'ENTERPRISE_EMAIL') return 'join'
  if (errorCode.value === 'INVITE_EXPIRED' || errorCode.value === 'INVITE_USED') return 'invite'
  return ''
})

function ssoHref(id) {
  const redirect = typeof route.query.redirect === 'string' && route.query.redirect.startsWith('/')
    ? route.query.redirect
    : '/home'
  let fail = '/login'
  if (portalEntry.value) {
    fail = view.value === 'employee' || view.value === 'join'
      ? `/portal/login?view=${view.value}`
      : '/portal/login'
  }
  return `/api/v1/auth/sso/start?idp_id=${encodeURIComponent(id)}&redirect=${encodeURIComponent(redirect)}&fail=${encodeURIComponent(fail)}`
}

function loginError(e) {
  if (e.code === 'EMAIL_TAKEN' || e.message === 'email already registered') return '这个邮箱已经注册'
  if (e.code === 'MEMBER_PENDING') return '账号已登记，等待企业管理员启用后再登录'
  if (e.code === 'ACCOUNT_DISABLED') return '账号已停用，请联系主账号启用'
  if (e.message === 'password must be at most 72 bytes') return '密码不能超过 72 字节'
  if (e.code === 'ENTERPRISE_EMAIL') return '这个邮箱属于已验证的企业域，请走员工加入'
  if (e.code === 'INVITE_EXPIRED') return '邀请已过期或无效'
  if (e.code === 'INVITE_USED') return '邀请已经使用过'
  if (e.code === 'DOMAIN_UNVERIFIED') return '这个邮箱域尚未验证，不能注册'
  if (e.code === 'DOMAIN_CONFLICT') return '企业邮箱域冲突'
  if (e.code === 'WRONG_ENTRY') return wrongEntryText()
  if (e.message === 'invalid credentials') return '账号或密码不正确'
  if (e.message === 'invalid email') return '请填写有效邮箱'
  if (e.message === 'tenant_name is required') return '请填写租户名称'
  if (e.message === 'password must be at least 6 characters') return '密码至少 6 位'
  return e.message
}

function wrongEntryText() {
  return portalEntry.value ? '平台账号请从管理控制台登录' : '客户账号请从客户门户登录'
}

function afterLoginPath(data) {
  const raw = route.query.redirect
  const scope = data?.data_scope?.type
  if (typeof raw === 'string' && raw.startsWith('/') && !raw.startsWith('//')) {
    const path = raw.split('?')[0]
    const page = pageByPath(path)
    if (page && menuVisible(page, scope)) return raw
  }
  return '/home'
}

function applyFailure(e) {
  errorCode.value = e.code || ''
  if (!errorCode.value && e.message === 'invalid credentials') errorCode.value = 'credentials'
  if (e.code === 'MEMBER_PENDING') {
    notice.value = '账号已登记，等待企业管理员启用后再登录'
    error.value = ''
    return
  }
  if (e.code === 'ACCOUNT_DISABLED') {
    notice.value = ''
    error.value = '账号已停用，请联系主账号启用'
    return
  }
  notice.value = ''
  error.value = loginError(e)
}

function goView(next) {
  if (!portalEntry.value) return
  const query = {}
  if (typeof route.query.redirect === 'string' && route.query.redirect.startsWith('/') && !route.query.redirect.startsWith('//')) {
    query.redirect = route.query.redirect
  }
  if (next === 'join') {
    const code = invite.value || (typeof route.query.invite === 'string' ? route.query.invite : '')
    if (code) query.invite = code
  }
  if (next !== 'login') query.view = next
  router.push({ path: '/portal/login', query })
}

async function register() {
  saving.value = true
  error.value = ''
  errorCode.value = ''
  notice.value = ''
  try {
    const data = await api.register({
      path: view.value,
      tenant_name: tenantName.value,
      display_name: displayName.value,
      invite: invite.value,
      email: email.value,
      password: password.value,
    })
    applyIdentity(data)
    if (data?.verify_token) sessionStorage.setItem('portal_verify_token', data.verify_token)
    router.replace('/home')
  } catch (e) {
    applyFailure(e)
  } finally {
    saving.value = false
  }
}

async function submit() {
  saving.value = true
  error.value = ''
  errorCode.value = ''
  notice.value = ''
  try {
    const data = await api.login({
      name: name.value,
      password: password.value,
      entry: portalEntry.value ? 'portal' : 'console',
    })
    applyIdentity(data)
    router.replace(afterLoginPath(data))
  } catch (e) {
    applyFailure(e)
  } finally {
    saving.value = false
  }
}

let methodsSeq = 0
async function loadMethods() {
  const seq = ++methodsSeq
  idps.value = []
  try {
    const data = await api.authMethods(methodsEntry.value)
    if (seq !== methodsSeq) return
    localEnabled.value = data.local_enabled !== false
    idps.value = data.items || []
  } catch {
    if (seq !== methodsSeq) return
    localEnabled.value = true
    idps.value = []
  }
}

function applyQuery() {
  error.value = ''
  errorCode.value = ''
  notice.value = ''
  const code = typeof route.query.error === 'string' ? route.query.error : ''
  if (code === 'sso') {
    error.value = '企业登录失败'
    errorCode.value = 'sso'
  } else if (code === 'wrong_entry') {
    error.value = wrongEntryText()
    errorCode.value = 'WRONG_ENTRY'
  } else if (code === 'member_pending') {
    notice.value = '账号已登记，等待企业管理员启用后再登录'
    errorCode.value = 'MEMBER_PENDING'
  } else if (code === 'account_disabled') {
    error.value = '账号已停用，请联系主账号启用'
    errorCode.value = 'ACCOUNT_DISABLED'
  }
  if (typeof route.query.invite === 'string') invite.value = route.query.invite
}

watch(methodsEntry, () => { loadMethods() }, { immediate: true })
watch(view, () => {
  reveal.value = false
  forgotOpen.value = false
  helpOpen.value = false
})
watch(() => route.fullPath, () => { applyQuery() }, { immediate: true })

onMounted(async () => {
  if (portalEntry.value && route.query.error === 'member_pending' && route.query.view !== 'employee') {
    const query = { ...route.query, view: 'employee' }
    await router.replace({ path: '/portal/login', query })
  }
})
</script>
