<template>
  <section class="card home-hero">
    <p class="eyebrow">{{ tenantPortal ? '客户门户' : '控制面' }}</p>
    <h1>总览</h1>
    <p v-if="menuCount" class="lead">你好，{{ session.user?.name }}。当前范围：{{ scope }}。{{ tenantPortal ? '下面是本租户余额、本期账单和 Key。' : '点下面的模块进入；之后可点侧栏「总览」随时回来。' }}</p>
    <p v-else class="lead">当前账号没有可显示的菜单。请联系管理员勾选能力码后重新登录。</p>
    <div v-if="emailUnverified" class="alert err" style="margin-top: 14px;">
      邮箱尚未验证。验证前不能充值。
      <form class="field-stack" style="margin-top: 10px;" @submit.prevent="verify">
        <input v-model="verifyToken" required placeholder="粘贴验证码" autocomplete="one-time-code" />
        <div class="actions">
          <button class="btn btn-sm" type="submit" :disabled="verifying">验证邮箱</button>
          <button class="btn secondary btn-sm" type="button" :disabled="verifying" @click="resend">重新发送</button>
        </div>
      </form>
      <p v-if="verifyMsg" class="muted tiny">{{ verifyMsg }}</p>
    </div>
    <ol v-if="!tenantPortal" class="pipe-chips" aria-label="网关处理顺序">
      <li>鉴权</li>
      <li>限流</li>
      <li>配额</li>
      <li>校验</li>
      <li>审核</li>
      <li>转发</li>
    </ol>
  </section>

  <section v-if="tenantPortal && (showBalance || showBill || showKeys)" class="hero-row">
    <article v-if="showBalance" class="hero-card">
      <div class="stat-kicker">可用余额</div>
      <div class="hero-money amt-available">{{ balanceText }}</div>
      <p class="muted tiny">只统计本租户账户。</p>
    </article>
    <article v-if="showBill" class="hero-card">
      <div class="stat-kicker">本期账单</div>
      <div class="hero-money">{{ billText }}</div>
      <p class="muted tiny">{{ billHint }}</p>
    </article>
    <article v-if="showKeys" class="hero-card">
      <div class="stat-kicker">API Key</div>
      <div class="hero-money">{{ keyCount }}</div>
      <p class="muted tiny">不含已吊销。</p>
    </article>
  </section>
  <section v-if="kycHint || pendingMembers > 0" class="card">
    <p v-if="kycHint" class="lead tight">{{ kycHint }} <router-link v-if="hasCap('kyc.read')" to="/kyc">去认证</router-link></p>
    <p v-if="pendingMembers > 0" class="lead tight">有 {{ pendingMembers }} 名员工待启用。 <router-link to="/members">打开成员</router-link></p>
  </section>

  <section v-for="g in groups" :key="g.name">
    <h2 class="section-label">{{ g.name }}</h2>
    <div class="home-grid" :data-cols="colCount(g.items.length)">
      <router-link v-for="item in g.items" :key="item.path" class="home-tile" :to="item.path">
        <strong>{{ item.name }}</strong>
        <span>{{ item.blurb }}</span>
      </router-link>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { session, hasAny, hasCap, applyIdentity, scopeLabel } from '../auth'
import { registry, menuVisible } from '../ui-registry'

const VERIFY_KEY = 'portal_verify_token'
const balanceText = ref('—')
const billText = ref('—')
const billHint = ref('还没有账单')
const keyCount = ref('—')
const verifyToken = ref('')
const verifyMsg = ref('')
const verifying = ref(false)

const tenantPortal = computed(() => session.data_scope?.type === 'tenant')
const showBalance = computed(() => tenantPortal.value && hasCap('account.read'))
const showBill = computed(() => tenantPortal.value && hasCap('bill.read'))
const showKeys = computed(() => tenantPortal.value && hasCap('token.read'))
const kycHint = ref('')
const pendingMembers = ref(0)
const emailUnverified = computed(() => session.requireVerifiedEmail && session.user?.email_status === 'unverified')
const allowed = computed(() => registry.filter((p) => p.menu && hasAny(p.caps) && menuVisible(p, session.data_scope?.type)))
const menuCount = computed(() => allowed.value.length)
const scope = computed(() => scopeLabel())
const groups = computed(() => {
  const out = []
  for (const item of allowed.value) {
    const name = tenantPortal.value ? (item.portalGroup || '其它') : (item.group || '其它')
    let g = out.find((x) => x.name === name)
    if (!g) {
      g = { name, items: [] }
      out.push(g)
    }
    g.items.push(item)
  }
  if (tenantPortal.value) {
    const order = ['选购', '费用', '资源', '通知']
    out.sort((a, b) => order.indexOf(a.name) - order.indexOf(b.name))
  }
  return out
})

function colCount(n) {
  if (n <= 1) return 1
  if (n === 2) return 2
  if (n === 4) return 4
  return 3
}

function money(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return '0.0000'
}

function currentBill(items) {
  const now = Date.now()
  const dated = (items || []).map((b) => ({
    ...b,
    end: new Date(b.period_end || b.period_start || 0).getTime(),
  }))
  const hit = dated.find((b) => {
    const start = new Date(b.period_start || 0).getTime()
    return Number.isFinite(start) && Number.isFinite(b.end) && now >= start && now < b.end
  })
  if (hit) return hit
  dated.sort((a, b) => b.end - a.end)
  return dated[0] || null
}

async function loadPortal() {
  if (!tenantPortal.value) return
  if (hasCap('account.read')) {
    try {
      const data = await api.listAccounts()
      const sum = (data.items || []).reduce((n, a) => n + Number(a.spendable || 0), 0)
      balanceText.value = money(sum)
    } catch {
      balanceText.value = '—'
    }
  }
  if (hasCap('bill.read')) {
    try {
      const data = await api.listBills('page_size=50')
      const bill = currentBill(data.items || [])
      if (!bill) {
        billText.value = '—'
        billHint.value = '还没有账单'
      } else {
        billText.value = money(bill.total_amount)
        billHint.value = bill.bill_no || '本期'
      }
    } catch {
      billText.value = '—'
    }
  }
  if (hasCap('token.read')) {
    try {
      const data = await api.listTokens('all')
      keyCount.value = String((data.items || []).filter((t) => t.status !== 'revoked').length)
    } catch {
      keyCount.value = '—'
    }
  }
  if (hasCap('kyc.read')) {
    try {
      const kyc = await api.getKYC()
      const status = kyc?.status || 'none'
      if (status !== 'verified') {
        kycHint.value = status === 'rejected'
          ? `认证被驳回${kyc.reject_reason ? '：' + kyc.reject_reason : ''}。`
          : '认证尚未通过。通过前不能后付、提额、对公或开放企业邮箱域。'
      }
    } catch {
      kycHint.value = ''
    }
  }
  if (hasCap('member.read')) {
    try {
      const data = await api.listMembers()
      pendingMembers.value = (data.items || []).filter((m) => m.status === 'pending').length
    } catch {
      pendingMembers.value = 0
    }
  }
}

async function verify() {
  verifying.value = true
  verifyMsg.value = ''
  try {
    await api.verifyEmail(verifyToken.value.trim())
    const me = await api.me()
    applyIdentity(me)
    sessionStorage.removeItem(VERIFY_KEY)
    verifyToken.value = ''
    verifyMsg.value = '邮箱已验证'
  } catch (e) {
    verifyMsg.value = e.message === 'invalid token' ? '验证码不正确或已过期' : e.message
  } finally {
    verifying.value = false
  }
}

async function resend() {
  verifying.value = true
  verifyMsg.value = ''
  try {
    const data = await api.resendVerify()
    if (data?.verify_token) {
      verifyToken.value = data.verify_token
      sessionStorage.setItem(VERIFY_KEY, data.verify_token)
      verifyMsg.value = '模拟邮件已生成验证码，填入后验证'
    } else {
      verifyMsg.value = '验证邮件已发送'
    }
  } catch (e) {
    verifyMsg.value = e.message
  } finally {
    verifying.value = false
  }
}

onMounted(() => {
  const saved = sessionStorage.getItem(VERIFY_KEY)
  if (saved) verifyToken.value = saved
  loadPortal()
})
</script>
