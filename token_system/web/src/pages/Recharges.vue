<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">可用余额合计</div>
      <div class="hero-money amt-available">{{ formatMoney(spendableSum) }}</div>
      <p class="muted tiny">支付成功后才会增加。同一事务写入 TOPUP。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">待支付</div>
      <div class="hero-money">{{ pendingCount }}</div>
      <p class="muted tiny">展示二维码或跳转链接；丢回调用补单。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">已入账笔数</div>
      <div class="hero-money">{{ confirmedCount }}</div>
      <p class="muted tiny">和流水页的 TOPUP 一一对应。</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <Can cap="recharge.read">
      <form class="inset-form" @submit.prevent="create">
        <div class="grid2">
          <div v-if="canPickTenant">
            <label>租户</label>
            <TenantSelect v-model="form.tenant_id" :tenants="tenants" required placeholder="选择要充值的租户" />
          </div>
          <div>
            <label>金额</label>
            <input v-model="form.amount" required inputmode="decimal" placeholder="例如 100.00" />
          </div>
          <div>
            <label>支付渠道</label>
            <SearchSelect
              v-model="form.psp"
              :options="pspOptions"
              required
              placeholder="选择支付渠道"
              search-placeholder="搜索微信 / 支付宝 / 人工"
            />
          </div>
        </div>
        <p class="muted tiny" style="margin-top:10px;">默认走微信/支付宝沙箱。人工确认只留给内网到账。测试充值入口已关闭。</p>
        <div class="actions" style="margin-top: 14px;">
          <button class="btn" type="submit" :disabled="saving">创建充值单</button>
        </div>
      </form>
    </Can>

    <div v-if="paying" class="inset-form" style="margin-top:16px;">
      <div class="stat-kicker">待支付</div>
      <p class="lead tight">{{ paying.recharge_no }} · {{ formatMoney(paying.amount) }} {{ paying.currency }}</p>
      <div class="pay-box">
        <div class="qr-frame">{{ (paying.payment && paying.payment.payment_no) || paying.payment_no }}</div>
        <div>
          <p class="muted tiny psp-inline">
            <PspMark :code="paying.payment?.psp || form.psp" />
            {{ pspLabel(paying.payment?.psp || form.psp) }} · {{ statusLabel(paying.status) }}
          </p>
          <a v-if="payURL(paying)" class="usage-link" :href="payURL(paying)" target="_blank" rel="noreferrer">打开支付链接</a>
          <p v-if="payURL(paying)" class="mono tiny">{{ payURL(paying) }}</p>
        </div>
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
            <th v-if="canConfirm || canRefund">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!loading && items.length === 0">
            <td :colspan="canConfirm || canRefund ? 7 : 6" class="muted">还没有充值单。</td>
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
            <td v-if="canConfirm || canRefund">
              <Can cap="recharge.confirm">
                <button
                  v-if="row.status === 'created' && isManual(row)"
                  class="btn btn-sm"
                  type="button"
                  :disabled="busy === row.recharge_no"
                  @click="confirmRow(row)"
                >确认到账</button>
                <button
                  v-else-if="row.status === 'created'"
                  class="btn btn-sm"
                  type="button"
                  :disabled="busy === row.recharge_no"
                  @click="confirmRow(row)"
                >补单</button>
                <button
                  v-if="row.status === 'created' && !isManual(row)"
                  class="btn secondary btn-sm"
                  type="button"
                  :disabled="busy === row.recharge_no"
                  @click="sandboxRow(row)"
                >沙箱支付</button>
              </Can>
              <Can cap="payment.refund">
                <button
                  v-if="row.status === 'confirmed' && row.payment?.payment_no && row.payment?.refund_status !== 'success'"
                  class="btn secondary btn-sm"
                  type="button"
                  :disabled="busy === row.recharge_no"
                  @click="refundRow(row)"
                >退款</button>
              </Can>
              <span v-if="row.status === 'confirmed' && row.payment?.refund_status === 'success'" class="muted tiny">已退款</span>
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
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import TenantSelect from '../components/TenantSelect.vue'
import SearchSelect from '../components/SearchSelect.vue'
import PspMark from '../components/PspMark.vue'
import { PSP_OPTIONS, pspLabel } from '../psp-options'

const items = ref([])
const accounts = ref([])
const tenants = ref([])
const error = ref('')
const notice = ref('')
const loading = ref(false)
const saving = ref(false)
const busy = ref('')
const paying = ref(null)
const filters = reactive({ tenant_id: '', status: '' })
const form = reactive({ tenant_id: '', amount: '', psp: 'wechat' })
const pspOptions = PSP_OPTIONS

const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const canConfirm = computed(() => hasCap('recharge.confirm'))
const canRefund = computed(() => hasCap('payment.refund'))

const spendableSum = computed(() => accounts.value.reduce((n, a) => n + Number(a.spendable || 0), 0))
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

function isManual(row) {
  return (row.payment?.psp || 'manual') === 'manual'
}

function payURL(row) {
  return row?.payment?.pay_url || row?.payment?.qr_code || ''
}

function query() {
  const q = new URLSearchParams()
  if (filters.tenant_id) q.set('tenant_id', filters.tenant_id)
  if (filters.status) q.set('status', filters.status)
  q.set('page_size', '50')
  return q.toString()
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
  error.value = ''
  notice.value = ''
  try {
    const tenantId = Number(form.tenant_id || session.data_scope?.tenant_id)
    const row = await api.createRecharge({ tenant_id: tenantId, amount: form.amount, psp: form.psp })
    form.amount = ''
    paying.value = row
    notice.value = row.payment?.pay_url
      ? `已创建 ${row.recharge_no}，请扫码或打开支付链接。`
      : `已创建 ${row.recharge_no}。`
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function confirmRow(row) {
  const label = isManual(row) ? '确认到账' : '向 PSP 查单补单'
  if (!window.confirm(`${label} ${row.tenant_name || row.tenant_id} ${formatMoney(row.amount)} ${row.currency}？`)) return
  busy.value = row.recharge_no
  error.value = ''
  notice.value = ''
  try {
    const out = await api.confirmRecharge(row.recharge_no)
    notice.value = out.status === 'confirmed'
      ? `已入账 ${formatMoney(row.amount)}，流水类型是 TOPUP。`
      : 'PSP 尚未支付，已记录查单。'
    paying.value = null
    await Promise.all([reload(), loadAccounts()])
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function sandboxRow(row) {
  const no = row.payment?.payment_no
  if (!no) {
    error.value = '没有支付单'
    return
  }
  busy.value = row.recharge_no
  error.value = ''
  try {
    await api.sandboxPay(no)
    notice.value = `沙箱支付成功，已入账 ${formatMoney(row.amount)}。`
    paying.value = null
    await Promise.all([reload(), loadAccounts()])
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function refundRow(row) {
  const no = row.payment?.payment_no
  if (!no) return
  if (!window.confirm(`原路退回 ${formatMoney(row.amount)} ${row.currency}？账本记 REFUND，不会写负 TOPUP。`)) return
  busy.value = row.recharge_no
  error.value = ''
  try {
    await api.refundPayment(no)
    notice.value = '退款成功，流水类型是 REFUND。'
    await Promise.all([reload(), loadAccounts()])
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function loadAccounts() {
  if (!hasCap('account.read')) return
  try { accounts.value = (await api.listAccounts()).items || [] } catch { accounts.value = [] }
}

onMounted(async () => {
  if (hasCap('tenant.read')) {
    try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
  }
  await Promise.all([reload(), loadAccounts()])
})
</script>

<style scoped>
.pay-box {
  display: flex;
  gap: 16px;
  align-items: center;
  margin-top: 10px;
}
.qr-frame {
  width: 148px;
  height: 148px;
  border: 8px solid #111;
  display: flex;
  align-items: center;
  justify-content: center;
  text-align: center;
  word-break: break-all;
  font-family: ui-monospace, monospace;
  font-size: 11px;
  padding: 8px;
  background:
    repeating-conic-gradient(#111 0% 25%, #fff 0% 50%) 0 0 / 12px 12px;
  color: #111;
  mix-blend-mode: difference;
}
</style>
