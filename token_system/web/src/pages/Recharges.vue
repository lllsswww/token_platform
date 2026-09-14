<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">可用余额合计</div>
      <div class="hero-money amt-available">{{ formatMoney(spendableSum) }}</div>
      <p class="muted tiny">确认到账后才会增加。未确认的充值不会冻也不会花。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">待确认</div>
      <div class="hero-money">{{ pendingCount }}</div>
      <p class="muted tiny">管理员点「确认到账」后，同一事务写入 TOPUP。</p>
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
            <select v-model="form.tenant_id" required>
              <option value="" disabled>选择要充值的租户</option>
              <option v-for="t in tenants" :key="t.id" :value="String(t.id)">{{ t.name }}</option>
            </select>
          </div>
          <div>
            <label>金额</label>
            <input v-model="form.amount" required inputmode="decimal" placeholder="例如 100.00" />
          </div>
        </div>
        <p class="muted tiny" style="margin-top:10px;">本阶段支付是人工确认。创建后会出现待确认单，到账后再点确认。</p>
        <div class="actions" style="margin-top: 14px;">
          <button class="btn" type="submit" :disabled="saving">创建充值单</button>
        </div>
      </form>
    </Can>

    <form class="filter-board" @submit.prevent="reload">
      <label v-if="canPickTenant">
        租户
        <select v-model="filters.tenant_id">
          <option value="">全部租户</option>
          <option v-for="t in tenants" :key="t.id" :value="String(t.id)">{{ t.name }}</option>
        </select>
      </label>
      <label>
        状态
        <select v-model="filters.status">
          <option value="">全部</option>
          <option value="created">待确认</option>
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
            <th>状态</th>
            <th>时间</th>
            <th v-if="canConfirm">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!loading && items.length === 0">
            <td :colspan="canConfirm ? 6 : 5" class="muted">还没有充值单。创建一笔后，确认到账就会增加可用余额。</td>
          </tr>
          <tr v-for="row in items" :key="row.recharge_no">
            <td class="mono">{{ row.recharge_no }}</td>
            <td>{{ row.tenant_name || ('#' + row.tenant_id) }}</td>
            <td class="num money amt-available">{{ formatMoney(row.amount) }} {{ row.currency }}</td>
            <td><span class="badge" :class="statusClass(row.status)">{{ statusLabel(row.status) }}</span></td>
            <td class="muted tiny">{{ formatTime(row.confirmed_at || row.created_at) }}</td>
            <td v-if="canConfirm">
              <button
                v-if="row.status === 'created'"
                class="btn btn-sm"
                type="button"
                :disabled="busy === row.recharge_no"
                @click="confirmRow(row)"
              >确认到账</button>
              <span v-else class="muted tiny">已入账</span>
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

const items = ref([])
const accounts = ref([])
const tenants = ref([])
const error = ref('')
const notice = ref('')
const loading = ref(false)
const saving = ref(false)
const busy = ref('')
const filters = reactive({ tenant_id: '', status: '' })
const form = reactive({ tenant_id: '', amount: '' })

const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const canConfirm = computed(() => hasCap('recharge.confirm'))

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
  return '待确认'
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
    const row = await api.createRecharge({ tenant_id: tenantId, amount: form.amount })
    form.amount = ''
    notice.value = canConfirm.value
      ? `已创建 ${row.recharge_no}，确认到账后余额才会增加。`
      : `已创建 ${row.recharge_no}，等待有确认权限的同事入账。`
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function confirmRow(row) {
  if (!window.confirm(`确认 ${row.tenant_name || row.tenant_id} 到账 ${formatMoney(row.amount)} ${row.currency}？`)) return
  busy.value = row.recharge_no
  error.value = ''
  notice.value = ''
  try {
    await api.confirmRecharge(row.recharge_no)
    notice.value = `已入账 ${formatMoney(row.amount)}，流水类型是 TOPUP。`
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
