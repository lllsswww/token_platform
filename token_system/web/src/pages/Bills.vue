<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">{{ portal ? '待付合计' : '本期应付（已出账未付）' }}</div>
      <div class="hero-money amt-frozen">{{ formatMoney(payableSum) }}</div>
      <p v-if="!portal" class="muted tiny">由 CHARGE 汇总，不可手填。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">{{ portal ? '账单数' : '已出账张数' }}</div>
      <div class="hero-money">{{ billedCount }}</div>
      <p v-if="!portal" class="muted tiny">红字调整不改已出账金额。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">对账异常</div>
      <div class="hero-money" :class="{ 'amt-frozen': mismatchCount }">{{ mismatchCount }}</div>
      <p class="muted tiny">{{ portal ? '需人工核对' : '仅标记 mismatched，不自动改账。' }}</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <p class="muted tiny"><router-link class="usage-link" to="/billing-guide">计费口径</router-link></p>
    <Can cap="bill.write">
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
      <p class="muted tiny" style="margin-top:10px;">{{ cycleHint(selectedCycle) }} 完整账期也会自动扫；重复出账返回已有账单。</p>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn" type="submit" :disabled="saving">按账期出账</button>
      </div>
    </form>
    </Can>

    <div class="bill-list">
      <article v-if="!loading && items.length === 0" class="empty-board" style="padding: 28px 8px;">
        <p class="lead">{{ portal ? '还没有账单。' : '还没有账单。有 CHARGE 后按账期出账。' }}</p>
      </article>
      <article v-for="row in items" :key="row.bill_no" class="bill-card" :class="{ open: open === row.bill_no }">
        <header class="bill-card-head" @click="toggle(row)">
          <div>
            <div class="account-name">{{ cycleLabel(row.billing_cycle) }} {{ row.period_label }} · {{ row.tenant_name || ('租户 #' + row.tenant_id) }}</div>
            <div class="muted tiny mono">{{ row.bill_no }}{{ row.due_at ? ' · 到期 ' + formatTime(row.due_at) : '' }}</div>
          </div>
          <div class="bill-head-meta">
            <span class="badge" :class="statusClass(row.status)">{{ statusLabel(row.status, row) }}</span>
            <span class="badge" :class="row.reconciliation_status === 'matched' ? 'on' : (row.reconciliation_status === 'mismatched' ? 'danger-badge' : 'warn')">
              {{ reconLabel(row.reconciliation_status) }}
            </span>
            <span class="badge off">{{ invoiceLabel(row.invoice_status) }}</span>
            <div class="stat-value money">{{ formatMoney(row.total_amount) }}</div>
          </div>
        </header>
        <div v-if="open === row.bill_no" class="bill-detail">
          <div class="usage-strip">
            <div>
              <span class="stat-kicker">Token</span>
              <strong class="money">{{ formatMoney(row.token_cost) }}</strong>
            </div>
            <div>
              <span class="stat-kicker">Compute</span>
              <strong class="money">{{ formatMoney(row.compute_cost) }}</strong>
            </div>
            <div>
              <span class="stat-kicker">Storage</span>
              <strong class="money">{{ formatMoney(row.storage_cost) }}</strong>
            </div>
            <div>
              <span class="stat-kicker">Network</span>
              <strong class="money">{{ formatMoney(row.network_cost) }}</strong>
            </div>
          </div>
          <p class="muted tiny">{{ portal ? '预付仅核对；后付需在支付单结清后销账。' : '金额来自已入账扣费；包月按 GPU / 存储 / 网络分列。预付不重扣；后付结清后销账。出账可作开票依据；红字调整退余额，原单金额不动。' }}</p>

          <h2 class="section-label">按模型明细</h2>
          <div class="table-wrap">
            <table>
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
                  <td colspan="4" class="muted">这个账期没有 CHARGE，总额为 0。</td>
                </tr>
                <tr v-for="ln in detail.lines || []" :key="ln.model">
                  <td class="mono">{{ ln.model }}</td>
                  <td class="num">{{ ln.request_count }}</td>
                  <td class="num mono">{{ ln.total_tokens }}</td>
                  <td class="num money">{{ formatMoney(ln.token_cost) }}</td>
                </tr>
              </tbody>
            </table>
          </div>

          <div v-if="ratingRows(detail).length">
            <h2 class="section-label">批价明细</h2>
            <p class="muted tiny">入账时批价快照，此处不再乘价。</p>
            <div class="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>计费项</th>
                    <th class="num">数量</th>
                    <th class="num">单价</th>
                    <th class="num">阶梯</th>
                    <th class="num">时段</th>
                    <th class="num">标价金额</th>
                    <th class="num">结算</th>
                  </tr>
                </thead>
                <tbody>
                  <template v-for="(r, ri) in ratingRows(detail)" :key="'rt-' + ri">
                    <tr v-for="(ln, i) in r.lines" :key="'rt-' + ri + '-' + i">
                      <td>{{ meterLabel(ln.meter) }}</td>
                      <td class="num mono">{{ ln.quantity }}</td>
                      <td class="num mono">{{ ln.unit_price }}</td>
                      <td class="num mono">{{ ln.tier_coef }}</td>
                      <td class="num mono">{{ ln.time_coef }}</td>
                      <td class="num money">{{ ln.list_amount }}</td>
                      <td class="num money">{{ i === 0 ? r.cost_real : '' }}</td>
                    </tr>
                  </template>
                </tbody>
              </table>
            </div>
          </div>

          <div v-if="detail.recon" class="recon-box" :class="detail.recon.matched ? 'ok' : 'err'">
            <div><strong>可结算用量</strong> {{ detail.recon.usage_tokens }}</div>
            <div><strong>流水 tokens</strong> {{ detail.recon.ledger_tokens }}</div>
            <div><strong>流水金额</strong> {{ formatMoney(detail.recon.ledger_amount) }}</div>
            <div><strong>账单金额</strong> {{ formatMoney(detail.recon.bill_amount) }}</div>
            <div><strong>金额差</strong> {{ formatMoney(detail.recon.amount_gap) }}</div>
            <div><strong>token 差</strong> {{ detail.recon.token_gap }}</div>
            <div v-if="detail.recon.funds_status"><strong>资金</strong> {{ reconLabel(detail.recon.funds_status) }} · 实收 {{ formatMoney(detail.recon.funds_settled) }} / 应收 {{ formatMoney(detail.recon.funds_expected) }}</div>
            <div v-if="Number(detail.adjustment_total) > 0"><strong>红字</strong> {{ formatMoney(detail.adjustment_total) }}</div>
          </div>

          <div v-if="(detail.adjustments || []).length">
            <h2 class="section-label">红字调整</h2>
            <div class="table-wrap">
              <table>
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
          </div>

          <div class="actions" style="justify-content:flex-start; margin-top: 12px;">
            <Can cap="bill.write">
              <button class="btn secondary btn-sm" type="button" :disabled="busy === row.bill_no" @click="recon(row)">重新对账</button>
              <button
                v-if="needsCollection(row)"
                class="btn btn-sm"
                type="button"
                :disabled="busy === row.bill_no"
                @click="collect(row)"
              >创建收款单</button>
              <button
                v-if="row.status === 'billed' || row.status === 'overdue' || row.status === 'issued'"
                class="btn btn-sm"
                type="button"
                :disabled="busy === row.bill_no"
                @click="markPaid(row)"
              >{{ needsCollection(row) ? '确认已收款' : '核对已出账' }}</button>
            </Can>
            <Can cap="bill.write">
              <form v-if="canAdjust(row)" style="display:flex; gap:8px; align-items:center; flex-wrap:wrap;" @submit.prevent="adjust(row)">
                <input v-model="adjustAmount" type="number" min="0" step="0.0001" placeholder="红字金额" required style="width:140px" />
                <input v-model="adjustReason" placeholder="原因，例如用量争议" required style="width:220px" />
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
import TenantSelect from '../components/TenantSelect.vue'
import { cycleHint, cycleLabel, defaultPeriod, quarterOptions } from '../billing-cycle'

const items = ref([])
const tenants = ref([])
const detail = ref({})
const open = ref('')
const error = ref('')
const notice = ref('')
const loading = ref(false)
const saving = ref(false)
const busy = ref('')
const adjustAmount = ref('')
const adjustReason = ref('')
const form = reactive({
  tenant_id: '',
  period: defaultPeriod('monthly'),
})
const portal = computed(() => isTenantScope())
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const selectedCycle = computed(() => {
  const id = Number(form.tenant_id || session.data_scope?.tenant_id)
  const hit = tenants.value.find((t) => Number(t.id) === id)
  return hit?.billing_cycle || 'monthly'
})
const quarters = computed(() => quarterOptions())
const payableSum = computed(() => items.value.filter((x) => x.status === 'billed' || x.status === 'overdue' || x.status === 'issued').reduce((n, x) => n + Number(x.total_amount || 0), 0))
const billedCount = computed(() => items.value.filter((x) => x.status !== 'unbilled').length)
const mismatchCount = computed(() => items.value.filter((x) => x.reconciliation_status === 'mismatched').length)

watch(selectedCycle, (cycle) => {
  form.period = defaultPeriod(cycle)
})

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return v || '0.0000'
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

function ratingRows(detail) {
  const rows = []
  for (const raw of detail?.ratings || []) {
    let doc = raw
    if (typeof raw === 'string') {
      try { doc = JSON.parse(raw) } catch { continue }
    }
    if (!doc || !Array.isArray(doc.lines) || !doc.lines.length) continue
    rows.push(doc)
  }
  return rows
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
  if (s === 'overdue') return '逾期'
  if (s === 'billed' || s === 'issued') return '已出账'
  return '未出账'
}

function statusClass(s) {
  if (s === 'paid') return 'on'
  if (s === 'overdue') return 'danger-badge'
  if (s === 'billed' || s === 'issued') return 'tone-available'
  return 'off'
}

function reconLabel(s) {
  if (s === 'matched') return '勾稽一致'
  if (s === 'mismatched') return '勾稽差异'
  return '待对账'
}

function invoiceLabel(s) {
  if (s === 'issued') return '已开票'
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
  error.value = ''
  notice.value = ''
  try {
    const tenantId = Number(form.tenant_id || session.data_scope?.tenant_id)
    const row = await api.generateBill({ tenant_id: tenantId, period: String(form.period) })
    notice.value = `已出账 ${row.bill_no}，总额 ${formatMoney(row.total_amount)}`
    await reload()
    await toggle(row)
  } catch (e) {
    error.value = e.message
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
  try {
    detail.value = await api.getBill(row.bill_no)
  } catch (e) {
    error.value = e.message
  }
}

async function recon(row) {
  busy.value = row.bill_no
  error.value = ''
  try {
    detail.value = await api.reconcileBill(row.bill_no)
    notice.value = detail.value.recon?.matched ? '勾稽一致' : '已标记 mismatched，金额未改'
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function collect(row) {
  busy.value = row.bill_no
  error.value = ''
  notice.value = ''
  try {
    const pay = await api.collectBill(row.bill_no)
    notice.value = `已有收款单 ${pay.payment_no}。到支付单页结清后，账单才会销账。`
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function adjust(row) {
  const amount = String(adjustAmount.value || '').trim()
  const reason = String(adjustReason.value || '').trim()
  if (!amount || !reason) return
  if (!window.confirm(`按 ${amount} 为账单 ${row.bill_no} 开红字并退回余额？原账单金额不会改。`)) return
  busy.value = row.bill_no
  error.value = ''
  try {
    detail.value = await api.adjustBill(row.bill_no, { amount, reason })
    notice.value = `已红字调整 ${detail.value.adjustment_total || amount}，余额已退回`
    adjustAmount.value = ''
    adjustReason.value = ''
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

async function markPaid(row) {
  const postpay = needsCollection(row)
  const ask = postpay
    ? `确认账单 ${row.bill_no} 的收款单已经结清？未结清不会销账。`
    : `核对账单 ${row.bill_no}？预付费用在扣费时已经划走，这里不再扣一次。`
  if (!window.confirm(ask)) return
  busy.value = row.bill_no
  error.value = ''
  try {
    detail.value = await api.markBillPaid(row.bill_no)
    notice.value = postpay ? '已收款，账单销账' : '已核对。预付费用此前已经从余额划走'
    await reload()
  } catch (e) {
    error.value = e.message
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
