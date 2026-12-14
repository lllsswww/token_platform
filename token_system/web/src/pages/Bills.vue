<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">{{ portal ? '待付合计' : '后付待收' }}</div>
      <div class="hero-money amt-frozen">{{ formatMoney(payableSum) }}</div>
      <p class="muted tiny">{{ portal ? '预付在调用时已经扣款。这里只剩后付还要付的金额。' : '只统计后付、红字之后还要收的金额。预付账单用来核对。' }}</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">{{ portal ? '账单数' : '已出账张数' }}</div>
      <div class="hero-money">{{ billedCount }}</div>
      <p v-if="!portal" class="muted tiny">预付和后付都算在内。红字不改已经出账的金额。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">对账异常</div>
      <div class="hero-money" :class="{ 'amt-frozen': mismatchCount }">{{ mismatchCount }}</div>
      <p class="muted tiny">{{ portal ? '金额对不上时需要人工看一下。' : '金额对不上会开工单。出账之后新产生的消费只做标记，不改这张账单。' }}</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>

    <p class="muted tiny"><router-link class="usage-link" to="/billing-guide">计费口径</router-link></p>
    <Can cap="bill.write">
    <div class="toolbar">
      <button class="btn" type="button" @click="startGenerate">按账期出账</button>
    </div>
    <DraftFormModal
      :track="record"
      :open="generating"
      title="按账期出账"
      subtitle="只能给已经结束的账期出账。"
      label="出账"
      :dirty="recordDirty"
      :resumed="formResumed"
    >
    <form class="inset-form" @submit.prevent="generate">
      <div class="grid2">
        <div v-if="canPickTenant">
          <label>租户</label>
          <TenantSelect v-model="form.tenant_id" :tenants="tenants" required placeholder="选择租户" />
        </div>
        <div>
          <label>账期（{{ cycleLabel(selectedCycle) }}）</label>
          <input v-if="selectedCycle === 'minutely'" v-model="form.period" type="datetime-local" step="60" required />
          <input v-else-if="selectedCycle === 'hourly'" v-model="form.period" type="datetime-local" step="3600" required />
          <input v-else-if="selectedCycle === 'daily'" v-model="form.period" type="date" required />
          <input v-else-if="selectedCycle === 'weekly'" v-model="form.period" type="week" required placeholder="2026-W12" />
          <select v-else-if="selectedCycle === 'quarterly'" v-model="form.period" required>
            <option v-for="q in quarters" :key="q.value" :value="q.value">{{ q.label }}</option>
          </select>
          <input v-else-if="selectedCycle === 'yearly'" v-model="form.period" type="number" min="2020" max="2100" required />
          <input v-else v-model="form.period" type="month" required />
        </div>
      </div>
      <p class="muted tiny" style="margin-top:10px;">{{ cycleHint(selectedCycle) }} 只能给已经结束的账期出账。还没结束的账期会拒绝。后台仍会自动扫已经结束的账期。</p>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
        <button class="btn" type="submit" :disabled="saving">按账期出账</button>
      </div>
    </form>
    </DraftFormModal>
    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
    </Can>

    <div class="bill-list">
      <article v-if="!loading && items.length === 0" class="empty-board" style="padding: 28px 8px;">
        <p class="lead">{{ portal ? '还没有账单。' : '还没有账单。账期结束后，有扣费才会出账。' }}</p>
      </article>
      <article v-for="row in items" :key="row.bill_no" class="bill-card" :class="{ open: open === row.bill_no }">
        <header class="bill-card-head" @click="toggle(row)">
          <div>
            <div class="account-name">{{ cycleLabel(row.billing_cycle) }} {{ row.period_label }} · {{ row.tenant_name || ('租户 #' + row.tenant_id) }}</div>
            <div class="muted tiny mono">{{ row.bill_no }}<template v-if="showDue(row)"> · 到期 {{ formatTime(row.due_at) }}</template></div>
          </div>
          <div class="bill-head-meta">
            <span class="badge" :class="statusClass(row)">{{ statusLabel(row.status, row) }}</span>
            <span class="badge" :class="reconBadgeClass(row.reconciliation_status)">
              {{ reconLabel(row.reconciliation_status) }}
            </span>
            <span class="badge off">{{ invoiceLabel(row.invoice_status) }}</span>
            <div class="stat-value money">{{ formatMoney(row.total_amount) }}</div>
          </div>
        </header>
        <div v-if="open === row.bill_no" class="bill-detail" @click.stop>
          <!-- 核心：费用构成（仅非零项） -->
          <div class="bill-core">
            <div class="bill-core-total">
              <span class="stat-kicker">账单合计</span>
              <strong class="money">{{ formatMoney(row.total_amount) }}</strong>
              <span class="muted tiny">{{ row.currency || 'CNY' }}</span>
            </div>
            <div class="bill-cost-chips">
              <span v-for="c in costChips(row)" :key="c.key" class="bill-chip">
                <span class="muted">{{ c.label }}</span>
                <strong class="money">{{ formatMoney(c.amount) }}</strong>
              </span>
              <span v-if="!costChips(row).length" class="muted tiny">本账期无分项费用</span>
            </div>
          </div>

          <!-- 核心：按模型汇总 -->
          <div class="bill-block">
            <h2 class="section-label">按模型</h2>
            <div class="table-wrap">
              <table class="bill-compact-table">
                <thead>
                  <tr>
                    <th>模型</th>
                    <th class="num">请求</th>
                    <th class="num">tokens</th>
                    <th class="num">金额</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-if="!(detail.lines || []).length">
                    <td colspan="4" class="muted">这个账期没有 CHARGE。</td>
                  </tr>
                  <tr v-for="ln in detail.lines || []" :key="ln.model">
                    <td class="mono">{{ ln.model }}</td>
                    <td class="num">{{ ln.request_count }}</td>
                    <td class="num mono">{{ formatInt(ln.total_tokens) }}</td>
                    <td class="num money">{{ formatMoney(ln.token_cost) }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>

          <!-- 对账：默认一行摘要 -->
          <div v-if="detail.recon" class="bill-recon-summary" :class="reconBoxClass(detail.recon)">
            <div class="bill-recon-head">
              <span class="badge" :class="reconBadgeClass(detail.recon.status)">{{ reconLabel(detail.recon.status) }}</span>
              <span class="muted tiny">{{ reconReasonLabel(detail.recon.reason || detail.recon.status) }}</span>
              <button class="btn link btn-sm" type="button" @click="showReconDetail = !showReconDetail">
                {{ showReconDetail ? '收起核对' : '核对明细' }}
              </button>
              <router-link
                v-if="detail.recon.status === 'mismatched' && !portal"
                class="usage-link"
                :to="`/recon-tickets?bill_no=${encodeURIComponent(row.bill_no)}`"
              >工单</router-link>
            </div>
            <p v-if="detail.recon.status === 'drifted'" class="muted tiny" style="margin:6px 0 0;">
              账单已冻结；账期内后续消费在流水中，属出账后新增，不是勾稽错误。
            </p>
            <div v-if="showReconDetail" class="bill-recon-grid">
              <div><span class="muted">流水金额</span> {{ formatMoney(detail.recon.ledger_amount) }}</div>
              <div><span class="muted">账单金额</span> {{ formatMoney(detail.recon.bill_amount) }}</div>
              <div><span class="muted">金额差</span> {{ formatMoney(detail.recon.amount_gap) }}</div>
              <div><span class="muted">用量 tokens</span> {{ formatInt(detail.recon.usage_tokens) }}</div>
              <div><span class="muted">流水 tokens</span> {{ formatInt(detail.recon.ledger_tokens) }}</div>
              <div><span class="muted">token 差</span> {{ formatInt(detail.recon.token_gap) }}</div>
              <div v-if="detail.recon.funds_status" class="bill-recon-span">
                <span class="muted">资金</span>
                {{ reconLabel(detail.recon.funds_status) }}
                · 实收 {{ formatMoney(detail.recon.funds_settled) }} / 应收 {{ formatMoney(detail.recon.funds_expected) }}
              </div>
              <div v-if="Number(detail.adjustment_total) > 0">
                <span class="muted">红字合计</span> {{ formatMoney(detail.adjustment_total) }}
              </div>
            </div>
          </div>

          <!-- 次要：批价快照，默认折叠；零值计费项与系数=1 不占主列 -->
          <details v-if="ratingCards(detail).length" class="bill-secondary">
            <summary>
              批价快照（{{ ratingCards(detail).length }} 笔）
              <span class="muted tiny">入账时快照，仅供核对</span>
            </summary>
            <div class="bill-rating-list">
              <article v-for="(card, ri) in ratingCards(detail)" :key="'rt-' + ri" class="bill-rating-card">
                <header class="bill-rating-head">
                  <span class="muted tiny">#{{ ri + 1 }}</span>
                  <strong class="money">{{ formatMoney(card.cost_real) }}</strong>
                  <span class="muted tiny">结算</span>
                  <span v-if="card.hasCoef" class="badge warn">含阶梯/峰谷</span>
                </header>
                <div class="table-wrap">
                  <table class="bill-compact-table">
                    <thead>
                      <tr>
                        <th>计费项</th>
                        <th class="num">数量</th>
                        <th class="num">单价</th>
                        <th v-if="card.hasCoef" class="num">阶梯</th>
                        <th v-if="card.hasCoef" class="num">时段</th>
                        <th class="num">小计</th>
                      </tr>
                    </thead>
                    <tbody>
                      <tr v-for="(ln, i) in card.lines" :key="'rt-' + ri + '-' + i">
                        <td>{{ meterLabel(ln.meter) }}</td>
                        <td class="num mono">{{ formatInt(ln.quantity) }}</td>
                        <td class="num mono">{{ formatPrice(ln.unit_price) }}</td>
                        <td v-if="card.hasCoef" class="num mono">{{ formatCoef(ln.tier_coef) }}</td>
                        <td v-if="card.hasCoef" class="num mono">{{ formatCoef(ln.time_coef) }}</td>
                        <td class="num money">{{ formatMoney(ln.list_amount) }}</td>
                      </tr>
                      <tr v-if="!card.lines.length">
                        <td :colspan="card.hasCoef ? 6 : 4" class="muted">无计费量（或均为 0）</td>
                      </tr>
                    </tbody>
                  </table>
                </div>
              </article>
            </div>
          </details>

          <details v-if="(detail.adjustments || []).length" class="bill-secondary">
            <summary>红字调整（{{ detail.adjustments.length }}）</summary>
            <div class="table-wrap">
              <table class="bill-compact-table">
                <thead>
                  <tr>
                    <th>单号</th>
                    <th>原因</th>
                    <th class="num">金额</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="adj in detail.adjustments" :key="adj.adjustment_no">
                    <td class="mono tiny">{{ adj.adjustment_no }}</td>
                    <td>{{ adj.reason }}</td>
                    <td class="num money">{{ formatMoney(adj.amount) }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
          </details>

          <div class="actions bill-detail-actions">
            <button
              v-if="portal && canPayBill && needsCollection(row)"
              class="btn btn-sm"
              type="button"
              :disabled="busy === row.bill_no"
              @click="settle(row)"
            >{{ busy === row.bill_no ? '支付中…' : '确认支付' }}</button>
            <Can cap="payment.settle">
              <button
                v-if="!portal && needsCollection(row)"
                class="btn btn-sm"
                type="button"
                :disabled="busy === row.bill_no"
                @click="settle(row)"
              >补单</button>
            </Can>
            <Can cap="bill.write">
              <button class="btn secondary btn-sm" type="button" :disabled="busy === row.bill_no" @click="recon(row)">重新对账</button>
              <button
                v-if="needsCollection(row)"
                class="btn btn-sm"
                type="button"
                :disabled="busy === row.bill_no"
                @click="collect(row)"
              >发起收款</button>
              <button
                v-if="row.status === 'billed' || row.status === 'overdue' || row.status === 'issued'"
                class="btn btn-sm"
                type="button"
                :disabled="busy === row.bill_no"
                @click="markPaid(row)"
              >{{ needsCollection(row) ? '确认已收款' : '核对已出账' }}</button>
            </Can>
            <Can cap="bill.write">
              <form v-if="canAdjust(row)" class="bill-adjust-form" @submit.prevent="adjust(row)">
                <input v-model="adjustAmount" type="number" min="0" step="0.0001" placeholder="红字金额" required />
                <input v-model="adjustReason" placeholder="原因" required />
                <button class="btn secondary btn-sm" type="submit" :disabled="busy === row.bill_no">红字调整</button>
              </form>
            </Can>
          </div>
        </div>
      </article>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { hasCap, isTenantScope, session } from '../auth'
import Can from '../components/Can.vue'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import TenantSelect from '../components/TenantSelect.vue'
import { cycleHint, cycleLabel, defaultPeriod, quarterOptions } from '../billing-cycle'
import { isReceivable, receivableAmount } from '../dashboard-util'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask: askConfirm } = useConfirm()
const toast = useToast()

const items = ref([])
const tenants = ref([])
const detail = ref({})
const open = ref('')
const error = ref('')
const loading = ref(false)
const saving = ref(false)
const generating = ref(false)
const busy = ref('')
const adjustAmount = ref('')
const adjustReason = ref('')
const showReconDetail = ref(false)
const form = reactive({
  tenant_id: '',
  period: defaultPeriod('monthly'),
})
const pageDraft = useDraftPage('bills')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'bill',
  open: generating,
  slot: () => 'bill:new',
  payload: () => ({ tenant_id: form.tenant_id, period: form.period }),
  title: () => '按账期出账',
  hint: () => String(form.period || ''),
  apply(payload) {
    form.tenant_id = payload.tenant_id || ''
    form.period = payload.period || defaultPeriod('monthly')
  },
})
const recordDirty = record.dirty

function startGenerate() {
  record.openFresh(() => {})
}
const portal = computed(() => isTenantScope())
const canPayBill = computed(() => hasCap('order.write') || hasCap('recharge.write'))
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const selectedCycle = computed(() => {
  const id = Number(form.tenant_id || session.data_scope?.tenant_id)
  const hit = tenants.value.find((t) => Number(t.id) === id)
  return hit?.billing_cycle || 'monthly'
})
const quarters = computed(() => quarterOptions())
const payableSum = computed(() => items.value.filter(isReceivable).reduce((n, row) => n + receivableAmount(row), 0))
const billedCount = computed(() => items.value.filter((x) => x.status !== 'unbilled').length)
const mismatchCount = computed(() => items.value.filter((x) => x.reconciliation_status === 'mismatched').length)

watch(selectedCycle, (cycle) => {
  form.period = defaultPeriod(cycle)
})

function showDue(row) {
  return !!row?.due_at && String(row.billing_mode || 'prepaid').toLowerCase() === 'postpay' && receivableAmount(row) > 0
}

function formatMoney(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return v || '0'
  if (n === 0) return '0'
  const s = n.toFixed(8).replace(/\.?0+$/, '')
  return s || '0'
}

function formatPrice(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return v || '0'
  if (n === 0) return '0'
  return n.toFixed(6).replace(/\.?0+$/, '')
}

function formatCoef(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return v || '1'
  if (Math.abs(n - 1) < 1e-12) return '1'
  return n.toFixed(4).replace(/\.?0+$/, '')
}

function formatInt(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return v ?? '0'
  return String(Math.trunc(n))
}

function formatTime(v) {
  if (!v) return ''
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

function needsCollection(row) {
  return row?.billing_mode === 'postpay' && Number(row.total_amount) > 0 && row.status !== 'paid'
}

function costChips(row) {
  const defs = [
    { key: 'token', label: 'Token', amount: row.token_cost },
    { key: 'compute', label: '算力', amount: row.compute_cost },
    { key: 'storage', label: '存储', amount: row.storage_cost },
    { key: 'network', label: '网络', amount: row.network_cost },
  ]
  return defs.filter((d) => Number(d.amount) > 0)
}

function parseRatingDoc(raw) {
  let doc = raw
  if (typeof raw === 'string') {
    try { doc = JSON.parse(raw) } catch { return null }
  }
  if (!doc || !Array.isArray(doc.lines)) return null
  return doc
}

function coefActive(v) {
  const n = Number(v)
  return Number.isFinite(n) && Math.abs(n - 1) > 1e-12
}

/** Compact rating cards: drop zero-qty meters; hide tier/time cols when all coef=1. */
function ratingCards(detail) {
  const out = []
  for (const raw of detail?.ratings || []) {
    const doc = parseRatingDoc(raw)
    if (!doc) continue
    const lines = (doc.lines || []).filter((ln) => Number(ln.quantity) > 0 || Number(ln.list_amount) > 0)
    const hasCoef = (doc.lines || []).some((ln) => coefActive(ln.tier_coef) || coefActive(ln.time_coef))
    out.push({
      cost_real: doc.cost_real,
      list_amount: doc.list_amount,
      lines,
      hasCoef,
    })
  }
  return out
}

function meterLabel(meter) {
  return {
    input: '输入',
    output: '输出',
    cache_read: '缓存读',
    cache_write: '缓存写',
    reasoning: '推理',
    tool_call: '工具调用',
    settlement_gap: '超出预冻结补扣',
  }[meter] || meter || '—'
}
function statusLabel(s, row) {
  if (s === 'paid') return row?.billing_mode === 'postpay' ? '已收款' : '已核对'
  if (s === 'overdue' && isReceivable(row)) return '逾期'
  if (s === 'billed' || s === 'issued' || s === 'overdue') return '已出账'
  return '未出账'
}

function statusClass(row) {
  const s = row?.status
  if (s === 'paid') return 'on'
  if (s === 'overdue' && isReceivable(row)) return 'danger-badge'
  if (s === 'billed' || s === 'issued' || s === 'overdue') return 'tone-available'
  return 'off'
}

function reconLabel(s) {
  if (s === 'matched') return '勾稽一致'
  if (s === 'mismatched') return '勾稽差异'
  if (s === 'drifted') return '出账后新增消费'
  return '待对账'
}

function reconBadgeClass(s) {
  if (s === 'matched') return 'on'
  if (s === 'mismatched') return 'danger-badge'
  if (s === 'drifted') return 'warn'
  return 'warn'
}

function reconBoxClass(recon) {
  if (!recon) return 'err'
  if (recon.matched || recon.status === 'matched') return 'ok'
  if (recon.status === 'drifted') return 'warn'
  return 'err'
}

function reconReasonLabel(r) {
  if (r === 'period_spend_drift') return '出账后账期内新增消费'
  if (r === 'token_mismatch') return '用量与流水 Token 不一致'
  if (r === 'amount_mismatch') return '账单金额与流水不一致'
  if (r === 'funds_mismatch') return '资金收付不一致'
  if (r === 'funds_pending') return '资金待结清'
  if (r === 'matched') return '一致'
  return r || '—'
}

function invoiceLabel(s) {
  if (s === 'requested') return '开票中'
  if (s === 'issued') return '已开票'
  if (s === 'credited') return '已红冲'
  if (s === 'red') return '红字发票'
  if (s === 'partial_red') return '部分红字'
  return '未开票'
}

function canAdjust(row) {
  return ['billed', 'issued', 'overdue', 'paid'].includes(row?.status) && Number(row?.total_amount) > 0
}

async function reload() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listBills('page_size=50')
    items.value = data.items || []
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

async function generate() {
  saving.value = true
  try {
    const tenantId = Number(form.tenant_id || session.data_scope?.tenant_id)
    const row = await api.generateBill({ tenant_id: tenantId, period: String(form.period) })
    record.settle()
    generating.value = false
    toast.success(`已出账 ${row.bill_no}，总额 ${formatMoney(row.total_amount)}`)
    await reload()
    await toggle(row)
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}

async function toggle(row) {
  if (open.value === row.bill_no) {
    open.value = ''
    return
  }
  open.value = row.bill_no
  showReconDetail.value = row.reconciliation_status === 'mismatched'
  try {
    detail.value = await api.getBill(row.bill_no)
  } catch (e) {
    toast.error(e)
  }
}

async function recon(row) {
  busy.value = row.bill_no
  try {
    detail.value = await api.reconcileBill(row.bill_no)
    const st = detail.value.recon?.status
    if (detail.value.recon?.matched) toast.success('勾稽一致')
    else if (st === 'drifted') toast.success('出账后新增消费（drifted），金额未改、不开工单')
    else toast.success('已标记勾稽差异，金额未改')
    await reload()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

async function collect(row) {
  busy.value = row.bill_no
  try {
    await api.collectBill(row.bill_no)
    toast.success(`已为 ${row.bill_no} 发起收款。客户可在这张账单上确认支付，到账后才会销账。`)
    await reload()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

async function settle(row) {
  const amt = formatMoney(row.total_amount)
  const ok = portal.value
    ? await askConfirm({
      level: 'caution',
      title: '确认支付账单',
      message: `账单 ${row.bill_no}，应付 ${amt}。`,
      impact: ['模拟支付会立即入账并销账', '销账后不能撤销'],
      confirmText: '确认支付',
    })
    : await askConfirm({
      level: 'caution',
      title: '按到账补单',
      message: `账单 ${row.bill_no}，金额 ${amt}。`,
      impact: ['客户还没付款时，请先发起收款', '确认后按到账处理，账单销账'],
      confirmText: '确认补单',
    })
  if (!ok) return
  busy.value = row.bill_no
  try {
    const out = await api.settleBill(row.bill_no)
    toast.success(out.status === 'paid' ? `${row.bill_no} 已支付并销账` : `${row.bill_no} 尚未到账`)
    await reload()
    if (open.value === row.bill_no) {
      try { detail.value = await api.getBill(row.bill_no) } catch { /* list already refreshed */ }
    }
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

async function adjust(row) {
  const amount = String(adjustAmount.value || '').trim()
  const reason = String(adjustReason.value || '').trim()
  if (!amount || !reason) return
  const ok = await askConfirm({
    level: 'danger',
    title: '红字调整并退回余额',
    message: `账单 ${row.bill_no}，红字金额 ${amount}。`,
    impact: [`${amount} 会退回客户余额`, '原账单金额不会改，调整记录不能删除', `原因：${reason}`],
    expect: row.bill_no,
    confirmText: '确认红字调整',
  })
  if (!ok) return
  busy.value = row.bill_no
  try {
    detail.value = await api.adjustBill(row.bill_no, { amount, reason })
    toast.success(`已红字调整 ${detail.value.adjustment_total || amount}，余额已退回`)
    adjustAmount.value = ''
    adjustReason.value = ''
    await reload()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

async function markPaid(row) {
  const postpay = needsCollection(row)
  const amt = formatMoney(row.total_amount)
  const ok = postpay
    ? await askConfirm({
      level: 'caution',
      title: '确认收款',
      message: `账单 ${row.bill_no}，金额 ${amt}。`,
      impact: ['确认收款单已经结清；未结清不会销账', '确认后账单销账'],
      confirmText: '确认收款',
    })
    : await askConfirm({
      level: 'caution',
      title: '核对账单',
      message: `账单 ${row.bill_no}，金额 ${amt}。`,
      impact: ['预付费用在扣费时已经划走，这里不再扣一次'],
      confirmText: '确认核对',
    })
  if (!ok) return
  busy.value = row.bill_no
  try {
    detail.value = await api.markBillPaid(row.bill_no)
    toast.success(postpay ? '已收款，账单销账' : '已核对。预付费用此前已经从余额划走')
    await reload()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

onMounted(async () => {
  if (hasCap('tenant.read')) {
    try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
  }
  await reload()
})
</script>
