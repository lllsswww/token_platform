<template>
  <section class="card">
    <p v-if="!portal" class="lead tight">可用是还能花的现金，冻结是未结算估额。赠送和套餐写在同一张卡上。信用额度是后付透支上限，不是赠送余额。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div v-if="canRecharge" class="hint-row">
      <router-link class="usage-link" to="/recharges">去充值</router-link>
    </div>

    <div v-if="!items.length && !loading" class="empty-board" style="padding: 28px 8px;">
      <p class="lead">{{ portal ? '还没有账户。首次请求时会自动开户。' : '还没有账户。先建租户，或等首次 Freeze 自动开户。' }}</p>
    </div>

    <div class="account-grid">
      <article v-for="item in items" :key="item.account_id" class="account-card">
        <header class="account-card-head">
          <div>
            <div class="account-name">{{ item.tenant_name || ('租户 #' + item.tenant_id) }}</div>
            <div class="muted tiny mono">#{{ item.account_id }} · {{ item.currency }} · {{ modeLabel(item.billing_mode) }}</div>
          </div>
          <span class="badge" :class="item.status === 'active' ? 'on' : 'off'">{{ item.status === 'active' ? '正常' : '停用' }}</span>
        </header>
        <div class="money-pair">
          <div>
            <div class="stat-kicker amt-available">可用</div>
            <div class="stat-value amt-available money">{{ formatMoney(item.spendable) }}</div>
          </div>
          <div>
            <div class="stat-kicker amt-frozen">冻结</div>
            <div class="stat-value amt-frozen money">{{ formatMoney(item.frozen_credit) }}</div>
          </div>
        </div>
        <div class="hold-mix" :title="'账面 ' + formatMoney(item.available_credit)">
          <span class="avail-part" :style="{ width: mixPct(item) + '%' }"></span>
        </div>
        <div class="muted tiny">账面 {{ formatMoney(item.available_credit) }} · 冻结 {{ formatMoney(item.frozen_credit) }} · 信用额度 {{ formatMoney(item.credit_limit) }}</div>
        <form v-if="canBilling && editing === item.account_id" class="inset-form" style="margin-top:12px;" @submit.prevent="saveCredit(item)">
          <label>信用额度</label>
          <input v-model="creditForm" required />
          <div class="actions" style="margin-top:10px;">
            <button class="btn secondary btn-sm" type="button" @click="editing = 0">取消</button>
            <button class="btn btn-sm" type="submit" :disabled="saving">保存额度</button>
          </div>
        </form>
        <button v-else-if="canBilling" class="btn link" type="button" @click="startCredit(item)">改信用额度</button>

        <div v-if="canCredit" class="wallet-block">
          <div class="money-pair wallet-pair">
            <div>
              <div class="stat-kicker">赠送剩余</div>
              <div class="stat-value money">{{ allowance(item, 'gift') }}</div>
            </div>
            <div>
              <div class="stat-kicker">套餐剩余</div>
              <div class="stat-value money">{{ allowance(item, 'bundle') }}</div>
            </div>
          </div>
          <p class="muted tiny">扣费先用赠送，再用套餐，最后用现金。过期剩余清零。</p>
          <ul v-if="walletsOf(item).length" class="wallet-list">
            <li v-for="row in walletsOf(item)" :key="row.id">
              <span class="wallet-kind">{{ kindLabel(row.kind) }}</span>
              <span class="money">{{ allowanceMoney(row.remaining) }}</span>
              <span class="wallet-meta muted tiny">{{ rowMeta(row) }}</span>
              <span class="badge" :class="statusClass(row)">{{ statusLabel(row) }}</span>
            </li>
          </ul>
          <p v-else class="muted tiny">还没有赠送或套餐额度。</p>
          <form v-if="canGrant && granting === item.account_id" class="inset-form" @submit.prevent="saveGrant(item)">
            <div class="wallet-form">
              <div>
                <label>金额（{{ item.currency || '结算币种' }}）</label>
                <input v-model="grantForm.remaining" inputmode="decimal" required placeholder="例如 10" />
              </div>
              <div>
                <label>到期时间</label>
                <input v-model="grantForm.expire_at" type="datetime-local" required />
              </div>
            </div>
            <p class="muted tiny">必须设置到期。未用完到期作废。</p>
            <div class="actions" style="margin-top:10px;">
              <button class="btn secondary btn-sm" type="button" @click="granting = 0">取消</button>
              <button class="btn btn-sm" type="submit" :disabled="saving">发放</button>
            </div>
          </form>
          <button v-else-if="canGrant" class="btn link" type="button" @click="startGrant(item)">发放赠送</button>
        </div>
      </article>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, isTenantScope } from '../auth'

const items = ref([])
const wallets = ref([])
const error = ref('')
const notice = ref('')
const loading = ref(false)
const saving = ref(false)
const editing = ref(0)
const granting = ref(0)
const creditForm = ref('')
const grantForm = reactive({ remaining: '', expire_at: '' })
const portal = computed(() => isTenantScope())
const canRecharge = computed(() => hasCap('recharge.write'))
const canBilling = computed(() => hasCap('tenant.billing.write'))
const canCredit = computed(() => hasCap('credit.read'))
const canGrant = computed(() => hasCap('credit.grant'))

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return v || '0.0000'
}

function allowanceMoney(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return '0.00'
  return n.toFixed(2)
}

function modeLabel(m) {
  return m === 'postpay' ? '后付费' : '预付'
}

function mixPct(item) {
  const avail = Number(item.available_credit) || 0
  const frozen = Number(item.frozen_credit) || 0
  if (avail <= 0) return 0
  return Math.max(4, Math.round(((avail - frozen) / avail) * 100))
}

function walletsOf(account) {
  return wallets.value.filter((row) => Number(row.tenant_id) === Number(account.tenant_id))
}

function usable(row) {
  if (!row || row.status !== 'active') return false
  const n = Number(row.remaining)
  if (!Number.isFinite(n) || n <= 0) return false
  const t = new Date(row.expire_at).getTime()
  return !Number.isNaN(t) && t > Date.now()
}

function allowance(account, kind) {
  const sum = walletsOf(account)
    .filter((row) => row.kind === kind && usable(row))
    .reduce((n, row) => n + Number(row.remaining || 0), 0)
  return allowanceMoney(sum)
}

function kindLabel(kind) {
  return kind === 'bundle' ? '套餐' : '赠送'
}

function expired(row) {
  const t = new Date(row.expire_at).getTime()
  return row.status !== 'active' || Number.isNaN(t) || t <= Date.now()
}

function statusLabel(row) {
  if (expired(row)) return '已过期'
  if (Number(row.remaining) <= 0) return '已用尽'
  return '有效'
}

function statusClass(row) {
  return statusLabel(row) === '有效' ? 'on' : 'off'
}

function formatTime(v) {
  if (!v) return ''
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return String(v)
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function rowMeta(row) {
  const parts = []
  if (row.bundle_id) parts.push('套餐 #' + row.bundle_id)
  if (row.order_no) parts.push(row.order_no)
  const when = formatTime(row.expire_at)
  if (when) parts.push(when + ' 到期')
  return parts.join(' · ')
}

function defaultExpire() {
  const d = new Date()
  d.setMonth(d.getMonth() + 1)
  d.setMinutes(d.getMinutes() - d.getTimezoneOffset())
  return d.toISOString().slice(0, 16)
}

function startCredit(item) {
  granting.value = 0
  editing.value = item.account_id
  creditForm.value = formatMoney(item.credit_limit)
  notice.value = ''
}

function startGrant(item) {
  editing.value = 0
  granting.value = item.account_id
  grantForm.remaining = ''
  grantForm.expire_at = defaultExpire()
  notice.value = ''
}

async function saveCredit(item) {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    await api.updateAccountCredit(item.account_id, { credit_limit: creditForm.value })
    editing.value = 0
    notice.value = '信用额度已更新'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function saveGrant(item) {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const expire = new Date(grantForm.expire_at)
    if (Number.isNaN(expire.getTime()) || expire.getTime() <= Date.now()) {
      error.value = '到期时间必须晚于现在'
      return
    }
    await api.grantCredit({
      tenant_id: Number(item.tenant_id),
      kind: 'gift',
      remaining: grantForm.remaining,
      expire_at: expire.toISOString(),
    })
    granting.value = 0
    notice.value = '已发放。未用完到期作废。'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listAccounts()
    items.value = data.items || []
    if (canCredit.value) {
      const credits = await api.listCredits()
      wallets.value = credits.items || []
    } else {
      wallets.value = []
    }
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.wallet-block {
  margin-top: 0.95rem;
  padding-top: 0.85rem;
  border-top: 1px solid var(--line);
}
.wallet-pair { margin-bottom: 0.35rem; }
.wallet-pair .stat-value { font-size: 1.2rem; }
.wallet-list {
  list-style: none;
  margin: 0.7rem 0 0.15rem;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
}
.wallet-list li {
  display: flex;
  align-items: center;
  gap: 0.55rem;
  padding: 0.42rem 0.6rem;
  border-radius: 0.7rem;
  background: rgba(255, 255, 255, 0.72);
}
.wallet-kind { min-width: 2.4rem; font-weight: 650; }
.wallet-meta { margin-left: auto; text-align: right; }
.wallet-form {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 0.75rem;
}
.inset-form { margin-top: 0.75rem; }
@media (max-width: 720px) {
  .wallet-list li { flex-wrap: wrap; }
  .wallet-meta { margin-left: 0; text-align: left; }
  .wallet-form { grid-template-columns: 1fr; }
}
</style>
