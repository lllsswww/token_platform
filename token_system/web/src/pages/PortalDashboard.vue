<template>
  <div class="dash">
    <header class="dash-head">
      <div>
        <p class="dash-kicker">客户门户</p>
        <h1>{{ hello() }}，{{ accountName() }}</h1>
        <p class="lead">{{ accountLead }}</p>
      </div>
      <div class="dash-head-side">
        <span class="muted tiny">更新于 {{ updated || '—' }}</span>
        <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="load">刷新</button>
      </div>
    </header>

    <div v-if="pendingInvites" class="alert ok">
      有 {{ pendingInvites }} 条企业邀请待处理。
      <router-link class="usage-link" to="/account/invites">去处理</router-link>
    </div>

    <div v-if="emailMissing" class="alert ok">
      企业邮箱还未绑定，不影响进入门户。
      <router-link class="usage-link" to="/account/email">去绑定</router-link>
    </div>

    <div v-if="emailUnverified" class="alert err">
      邮箱尚未验证。验证前不能充值。
      <form class="field-stack" @submit.prevent="verify">
        <input v-model="verifyToken" required placeholder="粘贴验证码" autocomplete="one-time-code" />
        <div class="actions">
          <button class="btn btn-sm" type="submit" :disabled="verifying">验证邮箱</button>
          <button class="btn secondary btn-sm" type="button" :disabled="verifying" @click="resend">重新发送</button>
        </div>
      </form>
      <p v-if="verifyMsg" class="muted tiny">{{ verifyMsg }}</p>
    </div>

    <div v-if="quick.length" class="dash-actions">
      <router-link v-for="item in quick" :key="item.path" :to="item.path">{{ item.name }}</router-link>
    </div>

    <p v-if="!settled" class="muted tiny dash-wait">正在汇总…</p>
    <p v-if="misses.length" class="alert err">部分数据没有加载：{{ misses.join('、') }}</p>

    <section v-if="kpis.length" class="dash-kpis" aria-label="账户指标">
      <article v-for="k in kpis" :key="k.label" class="kpi" :class="k.tone">
        <div class="stat-kicker">{{ k.label }}</div>
        <div class="kpi-value" :class="k.money ? 'kpi-money' : ''">{{ k.value }}<span v-if="k.unit" class="stat-den">{{ k.unit }}</span></div>
        <p class="stat-sub">{{ k.hint }}</p>
      </article>
    </section>

    <div class="dash-grid">
      <section v-if="canUsage" class="dash-panel" :class="showWallet ? 'span-8' : 'span-12'" data-panel="usage-day">
        <header class="dash-panel-head">
          <h2>{{ rangeTitle }}消耗</h2>
          <div class="dash-panel-tools">
            <span class="muted tiny">柱状图 · Token</span>
            <RangeSwitch v-model="range" />
          </div>
        </header>
        <PanelState :panel="usageDay" label="消耗统计">
          <BarChart :series="dailyTokens" :aria="`${rangeTitle} Token 柱状图`" />
          <div class="stack-row">
            <span>输入 / 输出</span>
            <div class="stack" role="img" :aria-label="`输入 ${promptTokens}，输出 ${completionTokens}`">
              <span class="stack-a" :style="{ flex: promptTokens }"></span>
              <span class="stack-b" :style="{ flex: completionTokens }"></span>
            </div>
            <span class="muted tiny">输入 {{ intFmt(promptTokens) }} · 输出 {{ intFmt(completionTokens) }}</span>
          </div>
          <p class="muted tiny" data-usage-note>{{ note }}账户中心能看到每一次明细。</p>
        </PanelState>
      </section>

      <section v-if="showWallet" class="dash-panel" :class="canUsage ? 'span-4' : 'span-6'">
        <header class="dash-panel-head">
          <h2>资金构成</h2>
          <span class="muted tiny">条形图 · 元</span>
        </header>
        <p v-if="!walletReady" class="muted tiny">{{ settled ? '资金没有加载。' : '正在汇总…' }}</p>
        <HBarList v-else :items="walletBars" money aria="可用、冻结、赠送余额" />
        <p class="muted tiny">账户余额是可花的现金。扣费顺序：赠送余额 → 账户余额。</p>
      </section>

      <section v-if="canUsage" class="dash-panel span-6" data-panel="usage-model">
        <header class="dash-panel-head">
          <h2>模型分布</h2>
          <span class="muted tiny">环形图 · Token · {{ rangeInfo(range).label }}</span>
        </header>
        <PanelState :panel="usageModel" label="模型分布" :lines="3">
          <DonutChart :slices="modelSlices" center="Token" aria="模型 Token 占比" />
        </PanelState>
      </section>

      <section class="dash-panel" :class="canUsage ? 'span-6' : 'span-12'">
        <header class="dash-panel-head">
          <h2>待处理</h2>
          <router-link v-if="hasCap('notify.read')" class="usage-link" to="/inbox">通知</router-link>
        </header>
        <ul class="todo-list">
          <li v-for="item in todos" :key="item.text" :class="item.tone">
            <router-link v-if="item.to" :to="item.to">{{ item.text }}</router-link>
            <span v-else>{{ item.text }}</span>
          </li>
          <li v-if="!settled" class="muted">正在汇总…</li>
          <li v-else-if="!todos.length" class="muted">账户、Key 和资源目前没有待办。</li>
        </ul>
        <div v-if="keyStats" class="key-row">
          <span class="badge on">生效 {{ keyStats.active }}</span>
          <span class="badge warn">待激活 {{ keyStats.pending }}</span>
          <span class="badge tone-frozen">冻结 {{ keyStats.frozen }}</span>
        </div>
        <div v-if="resourceLine" class="muted tiny resource-line">{{ resourceLine }}</div>
      </section>
    </div>

    <DashCatalog portal />
  </div>
</template>

<script setup>
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { session, hasCap, applyIdentity, accountName } from '../auth'
import { usePanel } from '../composables/usePanel'
import BarChart from '../components/BarChart.vue'
import HBarList from '../components/HBarList.vue'
import DonutChart from '../components/DonutChart.vue'
import DashCatalog from '../components/DashCatalog.vue'
import PanelState from '../components/PanelState.vue'
import RangeSwitch from '../components/RangeSwitch.vue'
import {
  hello, clock, money, intFmt, monthUsageQuery, pickCurrentBill, payableBill,
  collectStatus, isReceivable, payableStatuses, receivableAmount,
} from '../dashboard-util'
import {
  DEFAULT_USAGE_RANGE, rangeInfo, usageSummaryQuery, seriesFromBuckets, barsFromGroups, usageNote,
} from '../usage-summary'

const VERIFY_KEY = 'portal_verify_token'
const accounts = ref([])
const credits = ref([])
const bills = ref([])
const tokens = ref([])
// The usage panels read the server's SQL aggregate for the whole range
// (GET /usage/summary, limited to this tenant by the server), and load, fail
// and retry on their own.
const range = ref(DEFAULT_USAGE_RANGE)
const usageDay = usePanel(() => api.usageSummary(usageSummaryQuery(range.value)), { enabled: () => hasCap('usage.read') })
const usageModel = usePanel(() => api.usageSummary(usageSummaryQuery(range.value, 'model', { limit: 6 })), { enabled: () => hasCap('usage.read') })
const monthRequests = ref(null)
const openOrderTotal = ref(0)
const payableTotal = ref(0)
const payableComplete = ref(true)
const payableSum = ref(0)
const resourceLive = ref(0)
const resourceFailed = ref(0)
const bases = ref([])
const agents = ref([])
const unread = ref(0)
const kycHint = ref('')
const pendingMembers = ref(0)
const misses = ref([])
const updated = ref('')
const loading = ref(false)
const settled = ref(false)
const seen = reactive({
  accounts: false,
  credits: false,
  bills: false,
  tokens: false,
  month: false,
  orders: false,
  resources: false,
  bases: false,
  agents: false,
  notify: false,
  kyc: false,
  members: false,
})
let alive = true
const verifyToken = ref('')
const verifyMsg = ref('')
const verifying = ref(false)
const pendingInvites = ref(0)

const canUsage = computed(() => hasCap('usage.read'))
const canAccount = computed(() => hasCap('account.read'))
const canCredit = computed(() => hasCap('credit.read'))
const showWallet = computed(() => canAccount.value || canCredit.value)
const accountLead = computed(() => {
  const ds = session.data_scope || {}
  const name = accountName()
  const roles = session.roles || []
  if (roles.includes('tenant_user')) {
    const owner = ds.tenant_name || '企业账号'
    return `你是「${owner}」的子账号。用量和费用记在主账号上。看这个月用了多少、分给你的 Key 是否可用。`
  }
  if (ds.tenant_kind === 'personal') {
    return `这是你的个人账号「${name}」。只有你一个主账号，不能创建子账号。企业认证通过后，同一账号可以创建子账号，费用仍记在这个账号上。`
  }
  return `这是企业账号「${name}」。子账号的用量和费用记在这个账号上。看还能花多少、这个月用了多少、Key 和资源是否可用。`
})
const emailUnverified = computed(() => session.requireVerifiedEmail && session.user?.email_status === 'unverified')
const emailMissing = computed(() => !emailUnverified.value && !session.user?.email)

const quick = computed(() => [
  { path: '/recharges', name: '充值', caps: ['recharge.read'] },
  { path: '/tokens', name: 'API Key', caps: ['token.read'] },
  { path: '/catalog', name: '商品广场', caps: ['sku.read'] },
  { path: '/account-center?section=usage', name: '用量', caps: ['usage.read'] },
  { path: '/billing-details?section=bills', name: '账单', caps: ['bill.read'] },
].filter((item) => item.caps.some((c) => hasCap(c))))

const spendable = computed(() => accounts.value.reduce((n, a) => n + (Number(a.spendable) || 0), 0))
const frozen = computed(() => accounts.value.reduce((n, a) => n + (Number(a.frozen_credit) || 0), 0))
const postpayAccount = computed(() => accounts.value.length > 0 && accounts.value.every((a) => a.billing_mode === 'postpay'))
const creditLimit = computed(() => accounts.value.reduce((n, a) => n + (Number(a.credit_limit) || 0), 0))
const balanceTone = computed(() => {
  if (!accounts.value.length || spendable.value > 0 || postpayAccount.value || creditLimit.value > 0) return ''
  return 'tone-warn'
})
const gift = computed(() => sumCredit('gift'))
const current = computed(() => pickCurrentBill(bills.value))
const modeLabel = computed(() => {
  const mode = accounts.value[0]?.billing_mode
  if (mode === 'postpay') return '后付'
  if (mode === 'prepay') return '预付'
  return ''
})

const rangeTitle = computed(() => rangeInfo(range.value).title)
const dailyTokens = computed(() => seriesFromBuckets(usageDay.data?.items, 'total_tokens'))
const promptTokens = computed(() => Number(usageDay.data?.totals?.prompt_tokens) || 0)
const completionTokens = computed(() => Number(usageDay.data?.totals?.completion_tokens) || 0)
const note = computed(() => usageNote(usageDay.data?.totals, range.value))

const walletReady = computed(() => (canAccount.value && seen.accounts) || (canCredit.value && seen.credits))
const walletBars = computed(() => {
  const rows = []
  if (canAccount.value && seen.accounts) {
    rows.push({ label: '可用余额', value: spendable.value })
    rows.push({ label: '冻结', value: frozen.value })
  }
  if (canCredit.value && seen.credits) {
    rows.push({ label: '赠送余额', value: gift.value })
  }
  return rows
})

const modelSlices = computed(() => barsFromGroups(usageModel.data, 'total_tokens', (it) => it.label || it.key || '未知模型'))

const keyStats = computed(() => {
  if (!seen.tokens) return null
  const live = tokens.value.filter((t) => t.status !== 'revoked')
  return {
    active: live.filter((t) => t.status === 'active').length,
    pending: live.filter((t) => t.status === 'pending' || t.status === 'rotating').length,
    frozen: live.filter((t) => t.status === 'frozen').length,
  }
})

const resourceLine = computed(() => {
  const bits = []
  if (seen.resources) bits.push(`资源 ${resourceLive.value}`)
  if (seen.bases) bits.push(`知识库 ${bases.value.length}`)
  if (seen.agents) bits.push(`Agent ${agents.value.length}`)
  return bits.join(' · ')
})

const kpis = computed(() => {
  const out = []
  if (seen.accounts) {
    out.push({
      label: '可用余额',
      value: accounts.value.length ? money(spendable.value) : '—',
      hint: modeLabel.value ? `${modeLabel.value} · 冻结 ${money(frozen.value)}` : `冻结 ${money(frozen.value)}`,
      money: true,
      tone: balanceTone.value,
    })
  }
  if (seen.credits) {
    out.push({
      label: '赠送余额',
      value: money(gift.value),
      hint: '先于账户余额扣费，到期清零',
      money: true,
    })
  }
  if (seen.bills) {
    out.push({
      label: '本期账单',
      value: current.value ? money(current.value.total_amount) : '—',
      hint: current.value?.bill_no || '还没有账单',
      money: true,
      tone: current.value && payableBill(current.value) ? 'tone-warn' : '',
    })
  }
  if (seen.month && monthRequests.value != null) {
    out.push({ label: '本月请求', value: intFmt(monthRequests.value), hint: '成功调用 · 不含 4xx/5xx' })
  }
  if (keyStats.value) {
    const n = keyStats.value.active + keyStats.value.pending
    out.push({
      label: 'API Key',
      value: intFmt(n),
      hint: `冻结 ${keyStats.value.frozen} · 不含已吊销`,
      tone: n === 0 ? 'tone-warn' : '',
    })
  }
  if (seen.notify) {
    out.push({
      label: '未读通知',
      value: intFmt(unread.value),
      hint: '配额、资金、开通、认证',
      tone: unread.value ? 'tone-warn' : '',
    })
  }
  return out
})

const todos = computed(() => {
  const out = []
  if (seen.kyc && kycHint.value) out.push({ text: kycHint.value, to: '/kyc', tone: 'tone-warn' })
  if (seen.members && pendingMembers.value) out.push({ text: `${pendingMembers.value} 名子账号待启用`, to: '/account-center?section=accounts', tone: '' })
  if (seen.bills && payableTotal.value > 0) {
    const amount = payableComplete.value ? `，合计 ${payableSum.value.toFixed(4)}` : ''
    out.push({ text: `${payableTotal.value} 张账单待支付${amount}`, to: '/billing-details?section=bills', tone: 'tone-warn' })
  }
  if (seen.orders && openOrderTotal.value > 0) out.push({ text: `${openOrderTotal.value} 笔订单待支付`, to: '/orders', tone: '' })
  if (seen.resources && resourceFailed.value > 0) out.push({ text: `${resourceFailed.value} 个资源开通失败`, to: '/resources', tone: 'tone-danger' })
  const creditsKnown = !canCredit.value || seen.credits
  if (seen.accounts && creditsKnown && balanceTone.value && gift.value <= 0) {
    out.push({ text: '可用余额和额度都是 0', to: hasCap('recharge.read') ? '/recharges' : '', tone: 'tone-warn' })
  }
  return out
})

function usableCredit(x) {
  if (!x || x.status !== 'active') return false
  const n = Number(x.remaining)
  if (!Number.isFinite(n) || n <= 0) return false
  const t = new Date(x.expire_at).getTime()
  return !Number.isNaN(t) && t > Date.now()
}

function sumCredit(kind) {
  return credits.value.filter((x) => x.kind === kind && usableCredit(x)).reduce((n, x) => n + (Number(x.remaining) || 0), 0)
}

function mark(name, failed) {
  const next = new Set(misses.value)
  if (failed) next.add(name)
  else next.delete(name)
  misses.value = [...next]
}

async function load() {
  loading.value = true
  const jobs = []
  const track = (name, key, ok, run, apply) => {
    if (!ok) return
    jobs.push(run().then((data) => {
      apply(data)
      seen[key] = true
      mark(name, false)
    }).catch(() => mark(name, true)))
  }
  track('账户', 'accounts', canAccount.value, () => api.listAccounts(), (data) => { accounts.value = data.items || [] })
  track('额度', 'credits', canCredit.value, () => api.listCredits(), (data) => { credits.value = data.items || [] })
  track('账单', 'bills', hasCap('bill.read'), async () => {
    const [recent, payable] = await Promise.all([
      api.listBills('page_size=20'),
      collectStatus(api.listBills, payableStatuses),
    ])
    return { recent, payable }
  }, (data) => {
    bills.value = data.recent.items || []
    const due = (data.payable.items || []).filter(isReceivable)
    payableTotal.value = due.length
    payableComplete.value = data.payable.complete
    payableSum.value = due.reduce((n, x) => n + receivableAmount(x), 0)
  })
  track('Key', 'tokens', hasCap('token.read'), () => api.listTokens('all'), (data) => { tokens.value = data.items || [] })
  jobs.push(usageDay.load({ silent: true }), usageModel.load({ silent: true }))
  track('本月请求', 'month', canUsage.value, () => api.listUsage(monthUsageQuery()), (data) => {
    monthRequests.value = Number(data.total || 0)
  })
  track('订单', 'orders', hasCap('order.read'), () => api.listOrders('status=created&page_size=1'), (data) => {
    openOrderTotal.value = Number(data.total || 0)
  })
  track('资源', 'resources', hasCap('provisioning.read'), async () => {
    const [all, released, failed] = await Promise.all([
      api.listResources('page_size=1'),
      api.listResources('status=RELEASED&page_size=1'),
      api.listResources('status=FAILED&page_size=1'),
    ])
    return {
      live: Math.max(0, Number(all.total || 0) - Number(released.total || 0)),
      failed: Number(failed.total || 0),
    }
  }, (data) => {
    resourceLive.value = data.live
    resourceFailed.value = data.failed
  })
  track('知识库', 'bases', hasCap('kb.read'), () => api.listKnowledgeBases(), (data) => { bases.value = data.items || [] })
  track('Agent', 'agents', hasCap('agent.read'), () => api.listAgents(), (data) => { agents.value = data.items || [] })
  track('通知', 'notify', hasCap('notify.read'), () => api.listNotifications('unread=1'), (data) => { unread.value = data.unread || 0 })
  track('认证', 'kyc', hasCap('kyc.read'), () => api.getKYC(), (kyc) => {
    const status = kyc?.status || 'none'
    const admin = hasCap('member.write')
    if (status === 'verified' && kyc?.subject === 'enterprise' && !admin) {
      api.me().then((me) => applyIdentity(me)).catch(() => {})
    }
    if (status === 'verified' && (kyc?.subject === 'enterprise' || admin)) kycHint.value = ''
    else if (status === 'verified') kycHint.value = '个人实名已通过。申请企业管理员并通过审核后，才能创建子账号和分配额度'
    else if (status === 'rejected' && kyc?.subject === 'enterprise') kycHint.value = `申请被驳回${kyc.reject_reason ? '：' + kyc.reject_reason : ''}`
    else if (status === 'rejected') kycHint.value = `认证被驳回${kyc.reject_reason ? '：' + kyc.reject_reason : ''}`
    else if ((status === 'submitted' || status === 'reviewing') && kyc?.subject === 'enterprise') kycHint.value = '企业管理员申请审核中'
    else if (status === 'submitted' || status === 'reviewing') kycHint.value = '个人实名审核中'
    else if (!admin) kycHint.value = '申请企业管理员并通过审核后，才能创建子账号和分配额度'
    else kycHint.value = '认证尚未通过。通过前不能后付、提额、对公或开放企业邮箱域'
  })
  track('子账号', 'members', hasCap('member.read'), () => api.listMembers(), (data) => {
    pendingMembers.value = (data.items || []).filter((m) => m.status === 'pending').length
  })
  try {
    await Promise.all(jobs)
    if (alive) updated.value = clock()
  } finally {
    if (alive) {
      loading.value = false
      settled.value = true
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
  load()
  api.listMyInvites().then((data) => {
    pendingInvites.value = (data?.items || []).length
  }).catch(() => {})
})
// Switching the range replaces the question: forget the old numbers first.
watch(range, () => {
  for (const p of [usageDay, usageModel]) {
    p.reset()
    p.load()
  }
})
onUnmounted(() => {
  alive = false
  usageDay.reset()
  usageModel.reset()
})
</script>
