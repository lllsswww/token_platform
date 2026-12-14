<template>
  <section v-if="portal" class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">账户余额</div>
      <div class="hero-money amt-available">{{ formatMoney(spendableSum) }}</div>
      <p class="muted tiny">剩余可调用额度</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">赠送余额</div>
      <div class="hero-money">{{ formatMoney(giftSum) }}</div>
      <p class="muted tiny">有效赠送 {{ giftCount }} 笔，先于账户余额扣费</p>
    </article>
  </section>
  <section v-else class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">可用余额合计</div>
      <div class="hero-money amt-available">{{ formatMoney(spendableSum) }}</div>
      <p v-if="!portal" class="muted tiny">支付成功后入账。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">待支付</div>
      <div class="hero-money">{{ pendingCount }}</div>
      <p v-if="!portal" class="muted tiny">客户在本页确认支付。超时可补单。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">{{ portal ? '已入账' : '已入账笔数' }}</div>
      <div class="hero-money">{{ confirmedCount }}</div>
      <p v-if="!portal" class="muted tiny">对应流水中的 TOPUP。</p>
    </article>
  </section>

  <section class="card">
    <div v-if="emailUnverified" class="alert err">邮箱尚未验证，验证后才能充值。</div>
    <div v-if="error" class="alert err">{{ error }}</div>

    <Can cap="recharge.write">
      <div v-if="portal" class="asset-tabs">
        <button type="button" :class="{ on: payTab === 'online' }" @click="payTab = 'online'">在线充值</button>
        <button type="button" :class="{ on: payTab === 'auto' }" @click="payTab = 'auto'">自动充值</button>
        <button type="button" :class="{ on: payTab === 'transfer' }" @click="payTab = 'transfer'">对公转账汇款</button>
      </div>
      <p v-if="portal && payTab !== 'online'" class="muted">该方式尚未开通，请使用在线充值。确认支付仍走现有充值单。</p>
      <div v-if="!portal || payTab === 'online'" class="toolbar">
        <button class="btn" type="button" @click="startCreate">创建充值单</button>
      </div>
      <DraftFormModal
        v-if="!portal || payTab === 'online'"
        :track="record"
        :open="creating"
        title="创建充值单"
        subtitle="创建后在列表里确认支付。模拟支付不会打开微信或支付宝。"
        label="充值"
        :dirty="recordDirty"
        :resumed="formResumed"
      >
      <form class="inset-form" @submit.prevent="create">
        <div class="grid2">
          <div v-if="canPickTenant">
            <label>租户</label>
            <TenantSelect v-model="form.tenant_id" :tenants="tenants" required placeholder="选择要充值的租户" />
          </div>
          <div>
            <label>金额</label>
            <input v-model="form.amount" required inputmode="decimal" placeholder="例如 100.00" />
            <div v-if="portal" class="amount-picks">
              <button v-for="n in presets" :key="n" type="button" :class="{ on: form.amount === String(n) }" @click="form.amount = String(n)">¥ {{ n }}</button>
            </div>
          </div>
          <div>
            <label>支付渠道</label>
            <div v-if="portal" class="amount-picks">
              <button v-for="opt in pspOptions" :key="opt.value" type="button" :class="{ on: form.psp === opt.value }" @click="form.psp = opt.value">{{ opt.label }}</button>
            </div>
            <SearchSelect
              v-else
              v-model="form.psp"
              :options="pspOptions"
              required
              placeholder="选择支付渠道"
              search-placeholder="搜索微信 / 支付宝 / 人工"
            />
          </div>
        </div>
        <p class="muted tiny" style="margin-top:10px;">创建后在下面确认支付。模拟支付成功后余额增加，不会打开微信或支付宝。</p>
        <label v-if="portal" class="check">
          <input v-model="agreed" type="checkbox" />
          我已知晓充值资金不支持直接退款，确认支付即代表同意充值协议。
        </label>
        <div class="actions" style="margin-top: 14px;">
          <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
          <button class="btn" type="submit" :disabled="saving || (portal && !agreed)">创建充值单</button>
        </div>
      </form>
      </DraftFormModal>
      <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
    </Can>

    <div v-if="paying && paying.status !== 'confirmed'" class="inset-form" style="margin-top:16px;">
      <div class="stat-kicker">待支付</div>
      <p class="lead tight">{{ paying.recharge_no }} · {{ formatMoney(paying.amount) }} {{ paying.currency }}</p>
      <p class="muted tiny psp-inline">
        <PspMark :code="paying.payment?.psp || form.psp" />
        {{ pspLabel(paying.payment?.psp || form.psp) }} · {{ statusLabel(paying.status) }}
      </p>
      <p class="muted tiny">确认后立即入账。</p>
      <div class="actions" style="margin-top: 10px;">
        <button class="btn btn-sm" type="button" :disabled="busy === paying.recharge_no || (portal && !agreed)" @click="payRecharge(paying)">
          {{ busy === paying.recharge_no ? '支付中…' : '确认支付' }}
        </button>
      </div>
    </div>

    <form class="filter-board" @submit.prevent="reload">
      <label v-if="canPickTenant">
        租户
        <TenantSelect v-model="filters.tenant_id" :tenants="tenants" clearable empty-label="全部租户" placeholder="全部租户" />
      </label>
      <label>
        状态
        <select v-model="filters.status">
          <option value="">全部</option>
          <option value="created">待支付</option>
          <option value="confirmed">已入账</option>
        </select>
      </label>
      <div class="filter-actions">
        <button class="btn" type="submit" :disabled="loading">筛选</button>
        <CsvExportButton filename="充值记录" :columns="exportColumns" :rows="items" :fetch-page="fetchExportPage" date-label="创建时间" />
      </div>
    </form>

    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>单号</th>
            <th>租户</th>
            <th class="num">金额</th>
            <th>渠道</th>
            <th>状态</th>
            <th>时间</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!loading && items.length === 0">
            <td colspan="7" class="muted">还没有充值单。</td>
          </tr>
          <tr v-for="row in items" :key="row.recharge_no">
            <td class="mono">{{ row.recharge_no }}</td>
            <td>{{ row.tenant_name || ('#' + row.tenant_id) }}</td>
            <td class="num money amt-available">{{ formatMoney(row.amount) }} {{ row.currency }}</td>
            <td>
              <span class="psp-inline">
                <PspMark v-if="row.payment?.psp" :code="row.payment.psp" />
                {{ pspLabel(row.payment?.psp) }}
              </span>
            </td>
            <td><span class="badge" :class="statusClass(row.status)">{{ statusLabel(row.status) }}</span></td>
            <td class="muted tiny">{{ formatTime(row.confirmed_at || row.created_at) }}</td>
            <td>
              <button
                v-if="portal && row.status === 'created' && row.payment?.payment_no"
                class="btn btn-sm"
                type="button"
                :disabled="busy === row.recharge_no || !agreed"
                @click="payRecharge(row)"
              >确认支付</button>
              <Can cap="payment.settle">
                <button
                  v-if="!portal && row.status === 'created'"
                  class="btn btn-sm"
                  type="button"
                  :disabled="busy === row.recharge_no"
                  @click="confirmRow(row)"
                >补单</button>
              </Can>
              <Can cap="payment.refund">
                <button
                  v-if="!portal && row.status === 'confirmed' && row.payment?.status === 'PAID' && row.payment?.refund_status !== 'success'"
                  class="btn secondary btn-sm"
                  type="button"
                  :disabled="busy === row.recharge_no"
                  @click="refundRow(row)"
                >退款</button>
              </Can>
              <span v-if="row.status !== 'created' && (portal || row.payment?.refund_status === 'success')" class="muted tiny">{{ row.payment?.refund_status === 'success' ? '已退回' : '—' }}</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, isTenantScope, session } from '../auth'
import Can from '../components/Can.vue'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import TenantSelect from '../components/TenantSelect.vue'
import SearchSelect from '../components/SearchSelect.vue'
import PspMark from '../components/PspMark.vue'
import CsvExportButton from '../components/CsvExportButton.vue'
import { dateTimeText, inclusiveWindow, overrideWindow } from '../export-range'
import { PSP_OPTIONS, pspLabel } from '../psp-options'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask: askConfirm } = useConfirm()
const toast = useToast()

const items = ref([])
const accounts = ref([])
const tenants = ref([])
const error = ref('')
const loading = ref(false)
const saving = ref(false)
const creating = ref(false)
const busy = ref('')
const paying = ref(null)
const payTab = ref('online')
const agreed = ref(false)
const wallets = ref([])
const presets = [10, 50, 100, 1000, 2000, 5000, 10000]
const filters = reactive({ tenant_id: '', status: '' })
const form = reactive({ tenant_id: '', amount: '', psp: 'wechat' })
const pageDraft = useDraftPage('recharges')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'recharge',
  open: creating,
  slot: () => 'recharge:new',
  payload: () => ({ tenant_id: form.tenant_id, amount: form.amount, psp: form.psp, agreed: agreed.value }),
  title: () => '创建充值单',
  hint: () => form.amount ? `¥ ${form.amount}` : '',
  apply(payload) {
    form.tenant_id = payload.tenant_id || ''
    form.amount = payload.amount || ''
    form.psp = payload.psp || 'wechat'
    agreed.value = !!payload.agreed
  },
})
const recordDirty = record.dirty

function startCreate() {
  record.openFresh(() => {})
}
const pspOptions = PSP_OPTIONS

const portal = computed(() => isTenantScope())
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const emailUnverified = computed(() => session.requireVerifiedEmail && session.user?.email_status === 'unverified')

const spendableSum = computed(() => accounts.value.reduce((n, a) => n + Number(a.spendable || 0), 0))
function walletUsable(row) {
  if (!row || row.status !== 'active') return false
  const n = Number(row.remaining)
  if (!Number.isFinite(n) || n <= 0) return false
  const t = new Date(row.expire_at).getTime()
  return !Number.isNaN(t) && t > Date.now()
}
const giftRows = computed(() => wallets.value.filter((row) => row.kind === 'gift' && walletUsable(row)))
const giftCount = computed(() => giftRows.value.length)
const giftSum = computed(() => giftRows.value.reduce((n, row) => n + Number(row.remaining || 0), 0))
const pendingCount = computed(() => items.value.filter((x) => x.status === 'created').length)
const confirmedCount = computed(() => items.value.filter((x) => x.status === 'confirmed').length)

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return v || '0.0000'
}

function formatTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function statusLabel(s) {
  if (s === 'confirmed') return '已入账'
  if (s === 'failed') return '失败'
  return '待支付'
}

function statusClass(s) {
  if (s === 'confirmed') return 'on'
  if (s === 'failed') return 'danger-badge'
  return 'warn'
}

function query() {
  const q = new URLSearchParams()
  if (filters.tenant_id) q.set('tenant_id', filters.tenant_id)
  if (filters.status) q.set('status', filters.status)
  q.set('page_size', '50')
  return q.toString()
}

// CSV export. Amounts are the server's exact decimal strings.
const exportColumns = [
  { title: '充值单号', key: 'recharge_no' },
  { title: '租户', get: (r) => r.tenant_name || (r.tenant_id ? `#${r.tenant_id}` : '') },
  { title: '金额', key: 'amount' },
  { title: '币种', key: 'currency' },
  { title: '渠道', get: (r) => (r.payment?.psp ? pspLabel(r.payment.psp) : '') },
  { title: '状态', get: (r) => statusLabel(r.status) },
  { title: '创建时间', get: (r) => dateTimeText(r.created_at) },
  { title: '入账时间', get: (r) => dateTimeText(r.confirmed_at) },
  { title: '支付单号', get: (r) => r.payment?.payment_no || r.payment_no || '' },
]

// One page of the export: the page's tenant / status filter and the window
// chosen in the export panel. Recharges read `to` as inclusive.
function fetchExportPage({ page: pageNo, pageSize: size, from, to }) {
  const q = new URLSearchParams(query())
  q.set('page', String(pageNo))
  q.set('page_size', String(size))
  overrideWindow(q, inclusiveWindow({ from, to }))
  return api.listRecharges(q.toString())
}

async function reload() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listRecharges(query())
    items.value = data.items || []
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

async function create() {
  saving.value = true
  try {
    const tenantId = Number(form.tenant_id || session.data_scope?.tenant_id)
    const row = await api.createRecharge({ tenant_id: tenantId, amount: form.amount, psp: form.psp })
    record.settle()
    creating.value = false
    form.amount = ''
    paying.value = row
    toast.success(`已创建 ${row.recharge_no}。请确认支付，到账后余额增加。`)
    await reload()
    await loadAccounts()
  } catch (e) {
    if (e.code === 'EMAIL_UNVERIFIED') toast.error('邮箱尚未验证，验证后才能充值')
    else toast.error(e)
  } finally {
    saving.value = false
  }
}

async function payRecharge(row) {
  const no = row.payment?.payment_no
  if (!no) {
    toast.error('这笔充值还不能支付。')
    return
  }
  busy.value = row.recharge_no
  try {
    await api.sandboxPay(no)
    if (paying.value?.recharge_no === row.recharge_no) paying.value = null
    toast.success(`${row.recharge_no} 已入账，余额已增加。`)
    await reload()
    await loadAccounts()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

async function confirmRow(row) {
  const ok = await askConfirm({
    level: 'caution',
    title: '确认充值已到账',
    message: `充值 ${row.recharge_no}，金额 ${formatMoney(row.amount)} ${row.currency || ''}。`,
    impact: ['确认后余额增加，不能撤销（只能走退回）', '该操作会写入审计'],
    confirmText: '确认到账',
  })
  if (!ok) return
  busy.value = row.recharge_no
  try {
    const out = await api.confirmRecharge(row.recharge_no)
    toast.success(out.status === 'confirmed' ? `${row.recharge_no} 已入账` : `${row.recharge_no} 仍待支付`)
    await reload()
    await loadAccounts()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

async function refundRow(row) {
  const no = row.payment?.payment_no
  if (!no) return
  const ok = await askConfirm({
    level: 'danger',
    title: '退回充值',
    message: `充值 ${row.recharge_no}，金额 ${formatMoney(row.amount)} ${row.currency || ''}。`,
    impact: ['对应金额会从余额扣回', '该操作会写入审计'],
    expect: row.recharge_no,
    confirmText: '确认退回',
  })
  if (!ok) return
  busy.value = row.recharge_no
  try {
    await api.refundPayment(no)
    toast.success(`${row.recharge_no} 已退回。`)
    await reload()
    await loadAccounts()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

async function loadAccounts() {
  if (!hasCap('account.read')) return
  try { accounts.value = (await api.listAccounts()).items || [] } catch { accounts.value = [] }
}

onMounted(async () => {
  await Promise.all([reload(), loadAccounts()])
  if (portal.value && hasCap('credit.read')) {
    try { wallets.value = (await api.listCredits()).items || [] } catch { wallets.value = [] }
  }
})
</script>
