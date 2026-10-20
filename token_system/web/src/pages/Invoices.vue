<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">发票数</div>
      <div class="hero-money">{{ items.length }}</div>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">已开具</div>
      <div class="hero-money">{{ issuedCount }}</div>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">待开具</div>
      <div class="hero-money">{{ pendingCount }}</div>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div v-if="portal" class="toolbar">
      <button v-if="canWrite" class="btn" type="button" @click="drawer = true">申请发票</button>
    </div>
    <p v-if="portal" class="muted tiny">仅已出账账单可申请。金额由服务端按账单汇总，不能手填。个人租户不能开企业发票，抬头跟认证主体走。</p>

    <div v-if="drawer" class="drawer-mask" @click.self="drawer = false">
      <aside class="drawer" role="dialog" aria-label="申请发票">
        <div class="drawer-head">
          <h2>申请发票</h2>
          <button class="btn secondary btn-sm" type="button" @click="drawer = false">关闭</button>
        </div>
        <p class="muted tiny">可开金额以所选账单为准。下面仍是原有资料保存和按账单号申请。</p>
        <div class="field-stack">
          <div>
            <label>抬头</label>
            <input v-model="profile.title" :disabled="!canWrite" placeholder="企业名称" />
          </div>
          <div>
            <label>税号</label>
            <input v-model="profile.tax_no" :disabled="!canWrite" placeholder="统一社会信用代码" />
          </div>
          <div>
            <label>接收邮箱</label>
            <input v-model="profile.email" :disabled="!canWrite" type="email" placeholder="可选" />
          </div>
          <div class="actions">
            <button class="btn secondary" type="button" :disabled="busy" @click="syncProfile">从认证同步</button>
            <button class="btn secondary" type="button" :disabled="busy" @click="saveProfile">保存资料</button>
          </div>
          <form @submit.prevent="request">
            <label>账单号，逗号分隔</label>
            <input v-model="billNos" required placeholder="BILL-…" />
            <div class="actions" style="margin-top: 12px;">
              <button class="btn" type="submit" :disabled="busy || personal">申请发票</button>
            </div>
          </form>
        </div>
      </aside>
    </div>

    <h2 v-if="!portal" class="section-label">开票资料</h2>
    <div v-if="!portal" class="inset-form" style="margin-bottom: 18px;">
      <div class="grid2">
        <div v-if="canPickTenant">
          <label>租户</label>
          <TenantSelect v-model="tenantId" :tenants="tenants" required placeholder="选择租户" />
        </div>
        <div>
          <label>抬头</label>
          <input v-model="profile.title" :disabled="!canWrite" placeholder="企业名称" />
        </div>
        <div>
          <label>税号</label>
          <input v-model="profile.tax_no" :disabled="!canWrite" placeholder="统一社会信用代码" required />
        </div>
        <div>
          <label>接收邮箱</label>
          <input v-model="profile.email" :disabled="!canWrite" type="email" placeholder="可选" />
        </div>
      </div>
      <div class="actions" style="margin-top: 12px;">
        <template v-if="canWrite">
          <button class="btn secondary" type="button" :disabled="busy" @click="syncProfile">从认证同步</button>
          <button class="btn" type="button" :disabled="busy" @click="saveProfile">保存资料</button>
        </template>
      </div>
      <p v-if="personal" class="muted tiny">个人租户不能开企业发票。</p>
    </div>

    <form v-if="canWrite && !portal" class="inset-form" style="margin-bottom: 18px;" @submit.prevent="request">
      <label>申请开票（账单号，逗号分隔；金额由服务端汇总）</label>
      <input v-model="billNos" required placeholder="BILL-…" />
      <div class="actions" style="margin-top: 12px;">
        <button class="btn" type="submit" :disabled="busy || personal">申请开票</button>
      </div>
    </form>

    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>发票号</th>
            <th>抬头</th>
            <th class="num">金额</th>
            <th>状态</th>
            <th>账单</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!items.length">
            <td colspan="6" class="muted">还没有发票。</td>
          </tr>
          <tr v-for="row in items" :key="row.invoice_no">
            <td class="mono tiny">{{ row.invoice_no }}</td>
            <td>{{ row.title }}<div class="muted tiny">{{ row.tax_no }}</div></td>
            <td class="num money">{{ formatMoney(row.amount) }}</td>
            <td><span class="badge" :class="statusClass(row.status)">{{ statusLabel(row.status) }}</span></td>
            <td class="muted tiny mono">{{ (row.bill_nos || []).join(', ') }}</td>
            <td>
              <Can cap="invoice.issue">
                <button
                  v-if="row.status === 'requested' || row.status === 'issuing'"
                  class="btn btn-sm"
                  type="button"
                  :disabled="busy === row.invoice_no"
                  @click="issue(row)"
                >开具</button>
                <button
                  v-if="row.status === 'issued'"
                  class="btn secondary btn-sm"
                  type="button"
                  :disabled="busy === row.invoice_no"
                  @click="credit(row)"
                >红冲</button>
              </Can>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import Can from '../components/Can.vue'
import TenantSelect from '../components/TenantSelect.vue'

const items = ref([])
const tenants = ref([])
const tenantId = ref('')
const billNos = ref('')
const drawer = ref(false)
const error = ref('')
const notice = ref('')
const busy = ref(false)
const profile = reactive({ title: '', tax_no: '', email: '' })
const portal = computed(() => session.data_scope?.type === 'tenant')
const canPickTenant = computed(() => hasCap('tenant.read') && !portal.value)
const canWrite = computed(() => portal.value && hasCap('invoice.write'))
const personal = computed(() => session.data_scope?.tenant_kind === 'personal')
const issuedCount = computed(() => items.value.filter((x) => x.status === 'issued').length)
const pendingCount = computed(() => items.value.filter((x) => x.status === 'requested' || x.status === 'issuing').length)

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return v || '0.0000'
}

function statusLabel(s) {
  return ({ requested: '已申请', issuing: '开具中', issued: '已开具', rejected: '已驳回', credited: '已红冲' })[s] || s
}

function statusClass(s) {
  if (s === 'issued') return 'on'
  if (s === 'credited' || s === 'rejected') return 'danger-badge'
  if (s === 'issuing' || s === 'requested') return 'warn'
  return 'off'
}

function effectiveTenant() {
  return Number(tenantId.value || session.data_scope?.tenant_id || 0)
}

async function reload() {
  error.value = ''
  try {
    const tid = effectiveTenant()
    const qs = tid ? `tenant_id=${tid}&page_size=50` : 'page_size=50'
    const data = await api.listInvoices(qs)
    items.value = data.items || []
  } catch (e) {
    error.value = e.message
  }
}

async function loadProfile() {
  const tid = effectiveTenant()
  if (!tid) return
  try {
    const p = await api.getInvoiceProfile(`tenant_id=${tid}`)
    profile.title = p.title || ''
    profile.tax_no = p.tax_no || ''
    profile.email = p.email || ''
  } catch (e) {
    error.value = e.message
  }
}

async function saveProfile() {
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    const p = await api.updateInvoiceProfile({
      tenant_id: effectiveTenant(),
      title: profile.title,
      tax_no: profile.tax_no,
      email: profile.email,
    })
    profile.title = p.title || ''
    profile.tax_no = p.tax_no || ''
    profile.email = p.email || ''
    notice.value = '开票资料已保存'
  } catch (e) {
    error.value = e.code === 'KYC_REQUIRED' ? '企业认证通过后才能维护开票资料' : (e.code === 'INVOICE_PERSONAL_DENIED' ? '个人租户不能开企业发票' : e.message)
  } finally {
    busy.value = false
  }
}

async function syncProfile() {
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    const p = await api.syncInvoiceProfile({ tenant_id: effectiveTenant() })
    profile.title = p.title || ''
    profile.tax_no = p.tax_no || ''
    profile.email = p.email || ''
    notice.value = '已从认证同步抬头与税号'
  } catch (e) {
    error.value = e.code === 'KYC_REQUIRED' ? '企业认证通过后才能同步' : (e.code === 'INVOICE_PERSONAL_DENIED' ? '个人租户不能开企业发票' : e.message)
  } finally {
    busy.value = false
  }
}

async function request() {
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    const nos = billNos.value.split(/[,，\s]+/).map((s) => s.trim()).filter(Boolean)
    const row = await api.requestInvoice({ tenant_id: effectiveTenant(), bill_nos: nos })
    notice.value = `已申请 ${row.invoice_no}，金额 ${formatMoney(row.amount)}`
    billNos.value = ''
    drawer.value = false
    await reload()
  } catch (e) {
    if (e.code === 'INVOICE_AMOUNT_MISMATCH') error.value = '金额由账单汇总，不能手填'
    else if (e.code === 'KYC_REQUIRED') error.value = '企业认证通过后才能开票'
    else if (e.code === 'INVOICE_PERSONAL_DENIED') error.value = '个人租户不能开企业发票'
    else if (e.code === 'BILL_ALREADY_INVOICED') error.value = '账单已开票或申请中'
    else error.value = e.message
  } finally {
    busy.value = false
  }
}

async function issue(row) {
  busy.value = row.invoice_no
  error.value = ''
  try {
    await api.issueInvoice(row.invoice_no)
    notice.value = `已开具 ${row.invoice_no}`
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = false
  }
}

async function credit(row) {
  busy.value = row.invoice_no
  error.value = ''
  try {
    await api.creditInvoice(row.invoice_no)
    notice.value = `已红冲 ${row.invoice_no}`
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = false
  }
}

watch(tenantId, async () => {
  await loadProfile()
  await reload()
})

onMounted(async () => {
  try {
    if (canPickTenant.value) {
      const data = await api.listTenants()
      tenants.value = data.items || data || []
    }
    if (session.data_scope?.tenant_id) tenantId.value = String(session.data_scope.tenant_id)
    await loadProfile()
    await reload()
  } catch (e) {
    error.value = e.message
  }
})
</script>
