<template>
  <section class="auth-stage">
    <div class="auth-aside">
      <p class="eyebrow">{{ portalEntry ? '客户门户' : '管理控制台' }}</p>
      <template v-if="portalEntry">
        <h1>自助选购算力与模型服务</h1>
        <p class="lead">个人开发者和企业客户的自助入口：选购 GPU、存储、网络资源，签发 API 密钥调用模型，充值、查用量、看账单、开发票都在这里。</p>
        <ul class="auth-steps">
          <li>商品选购</li>
          <li>模型调用</li>
          <li>API 密钥</li>
          <li>资源管理</li>
          <li>充值账单</li>
          <li>发票开具</li>
        </ul>
      </template>
      <template v-else>
        <h1>管好平台的供给、规则与账目</h1>
        <p class="lead">平台管理员、运营和运维的工作台：接入模型渠道与算力资源，定价上架商品，配置准入策略，核对计费账目，盯住健康、告警与审计。</p>
        <ul class="auth-steps">
          <li>渠道接入</li>
          <li>商品定价</li>
          <li>准入策略</li>
          <li>算力调度</li>
          <li>计费对账</li>
          <li>观测审计</li>
        </ul>
      </template>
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
      <p v-if="view === 'register'" class="auth-lead">用手机号注册你的账号。注册完成即建立，名称就是账号名。个人账号不能创建子账号；企业认证通过后，同一账号可以创建子账号，费用记在主账号上。</p>
      <p v-if="view === 'join'" class="auth-lead">已有门户账号请登录后接受邀请。还没有账号时，用邀请链接设置密码加入；邮箱域注册后需管理员启用。</p>
      <p v-if="devCode && (view === 'sms' || view === 'register')" class="auth-note">开发环境验证码 {{ devCode }}</p>
      <div v-if="error" class="alert err">
        <span>{{ error }}</span>
        <button v-if="errorHint === 'help'" type="button" class="auth-link" @click="helpOpen = true">登录遇到困难</button>
        <button v-else-if="errorHint === 'login'" type="button" class="auth-link" @click="goView('sms')">去登录</button>
        <button v-else-if="errorHint === 'join'" type="button" class="auth-link" @click="goView('join')">去员工加入</button>
        <span v-else-if="errorHint === 'invite'" class="auth-hint">向管理员重新要邀请</span>
      </div>

      <form v-if="view === 'register'" class="field-stack" @submit.prevent="register">
        <div>
          <label for="reg-phone">手机号</label>
          <input id="reg-phone" v-model="phone" type="tel" inputmode="numeric" required autocomplete="tel" placeholder="11 位手机号" />
        </div>
        <div>
          <label for="reg-account">账号名</label>
          <input id="reg-account" v-model="accountTitle" maxlength="128" autocomplete="nickname" placeholder="不填则使用手机号" />
          <p class="auth-quiet">门户和账单都显示这个名字。登录仍用手机号。</p>
        </div>
        <div>
          <label for="reg-code">验证码</label>
          <div class="code-row">
            <input id="reg-code" v-model="smsCode" inputmode="numeric" autocomplete="one-time-code" required maxlength="6" placeholder="6 位验证码" />
            <button class="btn secondary" type="button" :disabled="saving || cooldown > 0" @click="sendCode('register')">
              {{ cooldown > 0 ? `${cooldown}s` : '获取验证码' }}
            </button>
          </div>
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
        <div>
          <label for="reg-password-2">再次输入密码</label>
          <div class="pwd-field">
            <input
              id="reg-password-2"
              v-model="passwordConfirm"
              :type="reveal ? 'text' : 'password'"
              required
              minlength="6"
              autocomplete="new-password"
              placeholder="再输入一次"
            />
          </div>
        </div>
        <button class="btn btn-cta" type="submit" :disabled="saving">
          <span>{{ saving ? '提交中…' : '注册并进入' }}</span>
          <span class="btn-ico" aria-hidden="true"><ArrowIcon /></span>
        </button>
      </form>

      <form v-else-if="view === 'join'" class="field-stack" @submit.prevent="register">
        <div>
          <label for="invite">邀请码（可空）</label>
          <input id="invite" v-model="invite" autocomplete="off" placeholder="没有可留空，改用企业邮箱" />
        </div>
        <div>
          <label for="reg-email">邮箱</label>
          <input id="reg-email" v-model="email" type="email" required autocomplete="email" placeholder="you@example.com" />
        </div>
        <div>
          <label for="join-password">密码</label>
          <div class="pwd-field">
            <input
              id="join-password"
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
          <span>{{ saving ? '提交中…' : '加入' }}</span>
          <span class="btn-ico" aria-hidden="true"><ArrowIcon /></span>
        </button>
      </form>

      <form v-else-if="view === 'login' && portalEntry" class="field-stack" @submit.prevent="continuePhone">
        <div>
          <label for="login-phone">手机号</label>
          <input id="login-phone" v-model="phone" type="tel" inputmode="numeric" required autocomplete="tel" placeholder="11 位手机号" />
        </div>
        <button class="btn btn-cta" type="submit" :disabled="saving">
          <span>{{ saving ? '查询中…' : '继续' }}</span>
          <span class="btn-ico" aria-hidden="true"><ArrowIcon /></span>
        </button>
      </form>

      <form v-else-if="view === 'sms'" class="field-stack" @submit.prevent="submitSms">
        <div class="auth-seg" role="tablist" aria-label="登录方式">
          <button type="button" role="tab" aria-selected="true">验证码登录</button>
          <button type="button" role="tab" aria-selected="false" @click="goView('password')">密码登录</button>
        </div>
        <div>
          <label for="sms-phone">手机号</label>
          <input id="sms-phone" v-model="phone" type="tel" inputmode="numeric" required autocomplete="tel" />
        </div>
        <div>
          <label for="sms-code">验证码</label>
          <div class="code-row">
            <input id="sms-code" v-model="smsCode" inputmode="numeric" autocomplete="one-time-code" required maxlength="6" placeholder="6 位验证码" />
            <button class="btn secondary" type="button" :disabled="saving || cooldown > 0" @click="sendCode('login')">
              {{ cooldown > 0 ? `${cooldown}s` : '获取验证码' }}
            </button>
          </div>
        </div>
        <button class="btn btn-cta" type="submit" :disabled="saving">
          <span>{{ saving ? '登录中…' : '登录' }}</span>
          <span class="btn-ico" aria-hidden="true"><ArrowIcon /></span>
        </button>
      </form>

      <form v-else-if="showPassword" class="field-stack" @submit.prevent="submit">
        <div v-if="view === 'password'" class="auth-seg" role="tablist" aria-label="登录方式">
          <button type="button" role="tab" aria-selected="false" @click="goView('sms')">验证码登录</button>
          <button type="button" role="tab" aria-selected="true">密码登录</button>
        </div>
        <div>
          <label for="login-name">{{ portalEntry ? (view === 'employee' ? '邮箱' : '手机号') : '账号' }}</label>
          <input
            id="login-name"
            v-model="loginName"
            required
            :type="view === 'employee' ? 'email' : (portalEntry ? 'tel' : 'text')"
            :autocomplete="view === 'employee' ? 'email' : (portalEntry ? 'tel' : 'username')"
            :placeholder="view === 'employee' ? 'name@company.com' : (portalEntry ? '11 位手机号' : '平台账号，或邮箱')"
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
        <p v-else-if="showPassword || view === 'sms' || (view === 'login' && portalEntry)" class="auth-or"><span>或者</span></p>
        <a v-for="idp in oidcItems" :key="idp.id" class="btn secondary auth-idp" :href="ssoHref(idp.id)">{{ idp.name }}</a>
      </div>

      <div class="auth-foot">
        <template v-if="view === 'employee'">
          <button type="button" class="auth-link" @click="goView('join')">还没有员工账号？加入企业</button>
          <button type="button" class="auth-link" @click="goView('login')">手机号登录</button>
        </template>
        <template v-if="view === 'register'">
          <button type="button" class="auth-link" @click="goView('login')">已有账号？去登录</button>
        </template>
        <template v-if="view === 'join'">
          <button type="button" class="auth-link" @click="goView('employee')">改用员工登录</button>
          <button type="button" class="auth-link" @click="goView('login')">手机号登录</button>
        </template>
        <template v-if="view === 'sms' || view === 'password'">
          <button type="button" class="auth-link" @click="goView('login')">换一个手机号</button>
        </template>
        <template v-if="view === 'login' || view === 'employee' || view === 'sms' || view === 'password'">
          <p v-if="view === 'login' && portalEntry" class="auth-quiet">未注册的手机号会自动进入注册</p>
          <p class="auth-quiet">刷新或重新打开页面后需要重新登录</p>
          <p v-if="!portalEntry" class="auth-quiet">仅限平台内部账号，忘记密码请联系平台管理员</p>
          <p v-else-if="view !== 'employee'" class="auth-quiet">忘记密码时改用手机验证码登录</p>
          <button type="button" class="auth-link" @click="helpOpen = !helpOpen">{{ helpOpen ? '收起' : '登录遇到困难' }}</button>
        </template>
      </div>
      <div v-if="helpOpen && (view === 'login' || view === 'employee' || view === 'sms' || view === 'password')" class="auth-help">
        <template v-if="portalEntry">
          <p>未注册的手机号会进入注册页。注册后即建立个人账号，不能创建子账号。需要企业身份时，登录后提交企业认证，通过后同一账号可以创建子账号，费用记在主账号上。</p>
          <p>登录可以用验证码，也可以用密码。忘记密码时改用验证码登录。</p>
          <p>企业员工用企业邮箱走员工登录，加入后需企业管理员启用。</p>
          <p>调用模型使用已签发的 sk- Key，不在这个页面登录。</p>
        </template>
        <template v-else>
          <p>这里只接受平台管理员创建的内部账号，包括管理员、运营和运维。</p>
          <p>客户账号请从客户门户登录，在这里会被拒绝。</p>
          <p>密码连续输错会锁定 15 分钟。忘记密码或账号被停用，请联系平台管理员处理。</p>
          <p>平台接入了企业身份源时，可以用上方的单点登录。</p>
        </template>
      </div>
    </section>
  </section>
</template>

<script setup>
import { computed, defineComponent, h, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { applyIdentity } from '../auth'
import { reasonText } from '../session-reason'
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

const titles = {
  login: '登录账号',
  sms: '验证码登录',
  password: '密码登录',
  employee: '员工登录',
  register: '注册账号',
  join: '员工加入',
}

const route = useRoute()
const router = useRouter()
const name = ref('')
const phone = ref('')
const accountTitle = ref('')
const invite = ref('')
const email = ref('')
const password = ref('')
const passwordConfirm = ref('')
const smsCode = ref('')
const devCode = ref('')
const cooldown = ref(0)
const error = ref('')
const errorCode = ref('')
const notice = ref('')
const saving = ref(false)
const reveal = ref(false)
const helpOpen = ref(false)
const localEnabled = ref(true)
const idps = ref([])
let cooldownTimer = 0

const portalEntry = computed(() => route.path.startsWith('/portal'))
const view = computed(() => {
  if (!portalEntry.value) return 'login'
  const raw = route.query.view
  if (raw === 'enterprise' || raw === 'personal' || raw === 'register') return 'register'
  if (raw === 'sms' || raw === 'password' || raw === 'employee' || raw === 'join') return raw
  return 'login'
})
const title = computed(() => (portalEntry.value ? titles[view.value] : '登录控制台') || '登录账号')
const loginName = computed({
  get() {
    return view.value === 'password' ? phone.value : name.value
  },
  set(value) {
    if (view.value === 'password') phone.value = value
    else name.value = value
  },
})
const oidcItems = computed(() => (idps.value || []).filter((i) => i.type === 'oidc'))
const hasLdap = computed(() => (idps.value || []).some((i) => i.type === 'ldap'))
const showPassword = computed(() => {
  if (view.value === 'password') return true
  if (view.value === 'employee') return localEnabled.value || hasLdap.value
  return !portalEntry.value && (localEnabled.value || hasLdap.value)
})
const showOidc = computed(() => oidcItems.value.length > 0 && (view.value === 'login' || view.value === 'sms' || view.value === 'password' || view.value === 'employee' || view.value === 'join'))
const methodsEntry = computed(() => {
  if (!portalEntry.value) return 'console'
  if (view.value === 'employee' || view.value === 'join') return 'join'
  return 'portal'
})
const errorHint = computed(() => {
  if (errorCode.value === 'credentials') return 'help'
  if (errorCode.value === 'EMAIL_TAKEN' || errorCode.value === 'PHONE_TAKEN') return 'login'
  if (errorCode.value === 'ENTERPRISE_EMAIL') return 'join'
  if (errorCode.value === 'INVITE_EXPIRED' || errorCode.value === 'INVITE_USED' || errorCode.value === 'INVITE_REVOKED') return 'invite'
  if (errorCode.value === 'INVITE_NEEDS_LOGIN') return 'login'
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
  if (e.code === 'PHONE_TAKEN' || e.message === 'phone already registered') return '这个手机号已经注册'
  if (e.code === 'PHONE_UNKNOWN') return '这个手机号还没有注册'
  if (e.code === 'SMS_LIMITED') return '验证码发送太频繁，请稍后再试'
  if (e.code === 'CODE_EXPIRED' || e.message === 'code expired') return '验证码已过期，请重新获取'
  if (e.message === 'invalid code') return '验证码不正确'
  if (e.message === 'invalid phone') return '请填写有效的 11 位手机号'
  if (e.message === 'display_name is too long') return '账号名不能超过 128 个字'
  if (e.message === 'password mismatch') return '两次输入的密码不一致'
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
  if (e.status === 429 || e.code === 'LOGIN_LOCKED') return '密码错误次数过多，请 15 分钟后再试'
  if (e.message === 'invalid credentials') {
    return !portalEntry.value || view.value === 'employee' ? '账号或密码不正确' : '手机号或密码不正确'
  }
  if (e.message === 'invalid email') return '请填写有效邮箱'
  if (e.message === 'password must be at least 6 characters') return '密码至少 6 位'
  if (e.message === 'sms unavailable') return '短信通道未配置'
  return e.message
}

function wrongEntryText() {
  return portalEntry.value ? '平台账号请从管理控制台登录' : '客户账号请从客户门户登录'
}

async function enterPortal(data, fresh) {
  applyIdentity(data)
  if (data?.must_change_password) {
    router.replace('/account/password')
    return
  }
  if (typeof route.query.invite === 'string' && route.query.invite) {
    router.replace({ path: '/account/invites', query: { code: route.query.invite } })
    return
  }
  if (fresh) {
    router.replace('/kyc')
    return
  }
  const dest = afterLoginPath(data)
  const roles = data?.roles || []
  const individual = roles.includes('individual') && !roles.includes('tenant_admin')
  if (portalEntry.value && individual && !(typeof route.query.redirect === 'string' && route.query.redirect.startsWith('/'))) {
    try {
      const kyc = await api.getKYC()
      const st = kyc?.status
      if (st === 'submitted' || st === 'reviewing' || st === 'rejected' || (st === 'verified' && kyc?.subject === 'enterprise')) {
        router.replace('/kyc')
        return
      }
    } catch {
      /* 首页仍会提示下一步 */
    }
  }
  router.replace(dest)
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
  if (!errorCode.value && (e.message === 'invalid credentials' || e.message === 'invalid code')) errorCode.value = 'credentials'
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
  if (e.code === 'PHONE_UNKNOWN') {
    notice.value = ''
    error.value = '这个手机号还没有注册'
    goView('register')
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
  if (phone.value) query.phone = phone.value.trim()
  if (next === 'join') {
    const code = invite.value || (typeof route.query.invite === 'string' ? route.query.invite : '')
    if (code) query.invite = code
  }
  if (next !== 'login') query.view = next
  router.push({ path: '/portal/login', query })
}

async function continuePhone() {
  saving.value = true
  error.value = ''
  errorCode.value = ''
  notice.value = ''
  try {
    const data = await api.phoneStatus(phone.value.trim())
    if (data?.registered) goView('sms')
    else goView('register')
  } catch (e) {
    applyFailure(e)
  } finally {
    saving.value = false
  }
}

async function sendCode(purpose) {
  saving.value = true
  error.value = ''
  errorCode.value = ''
  devCode.value = ''
  try {
    const data = await api.sendLoginCode(phone.value.trim(), purpose)
    if (data?.dev_code) devCode.value = data.dev_code
    cooldown.value = 60
    window.clearInterval(cooldownTimer)
    cooldownTimer = window.setInterval(() => {
      cooldown.value -= 1
      if (cooldown.value <= 0) window.clearInterval(cooldownTimer)
    }, 1000)
  } catch (e) {
    applyFailure(e)
  } finally {
    saving.value = false
  }
}

async function register() {
  saving.value = true
  error.value = ''
  errorCode.value = ''
  notice.value = ''
  try {
    if (view.value === 'register' && password.value !== passwordConfirm.value) {
      error.value = '两次输入的密码不一致'
      return
    }
    const body = view.value === 'register'
      ? {
          path: 'personal',
          phone: phone.value.trim(),
          display_name: accountTitle.value.trim(),
          code: smsCode.value.trim(),
          password: password.value,
          password_confirm: passwordConfirm.value,
        }
      : {
          path: 'join',
          invite: invite.value,
          email: email.value,
          password: password.value,
        }
    const data = await api.register(body)
    if (data?.verify_token) sessionStorage.setItem('portal_verify_token', data.verify_token)
    if (view.value === 'register') await enterPortal(data, true)
    else await enterPortal(data, false)
  } catch (e) {
    applyFailure(e)
  } finally {
    saving.value = false
  }
}

async function submitSms() {
  saving.value = true
  error.value = ''
  errorCode.value = ''
  notice.value = ''
  try {
    const data = await api.login({
      phone: phone.value.trim(),
      code: smsCode.value.trim(),
      method: 'sms',
      entry: 'portal',
    })
    await enterPortal(data, false)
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
    const portalPhone = portalEntry.value && view.value === 'password'
    const data = await api.login(portalPhone
      ? { phone: phone.value.trim(), password: password.value, method: 'password', entry: 'portal' }
      : { name: name.value, password: password.value, entry: portalEntry.value ? 'portal' : 'console' })
    await enterPortal(data, false)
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
  // why the session ended (batch 2D): refresh / expired / idle / other_tab
  const why = reasonText(route.query.reason)
  if (why && !error.value) notice.value = why
  if (route.query.notice === 'updated') {
    notice.value = '密码已更新，请用新密码登录'
  }
  if (typeof route.query.invite === 'string') invite.value = route.query.invite
  if (typeof route.query.phone === 'string' && route.query.phone) phone.value = route.query.phone
}

watch(methodsEntry, () => { loadMethods() }, { immediate: true })
watch(view, () => {
  reveal.value = false
  helpOpen.value = false
})
watch(() => route.fullPath, () => { applyQuery() }, { immediate: true })

onMounted(async () => {
  if (portalEntry.value && route.query.error === 'member_pending' && route.query.view !== 'employee') {
    const query = { ...route.query, view: 'employee' }
    await router.replace({ path: '/portal/login', query })
  }
})

onUnmounted(() => {
  window.clearInterval(cooldownTimer)
})
</script>
