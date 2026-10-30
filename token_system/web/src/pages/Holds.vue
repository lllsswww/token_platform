<template>
  <section class="card">
    <p class="lead tight">还没释放的占额。过期且没有心跳时，回收器会退回冻结并写流水，不会悄悄改余额。</p>
    <div v-if="error" class="alert err">{{ error }}</div>

    <form class="filter-board" @submit.prevent="applyFilters">
      <label v-if="canPickTenant">
        租户
        <TenantSelect v-model="filters.tenant_id" :tenants="tenants" clearable empty-label="全部租户" placeholder="全部租户" />
      </label>
      <label>
        状态
        <select v-model="filters.status">
          <option value="">未释放</option>
          <option value="ACTIVE">ACTIVE</option>
          <option value="RELEASED">RELEASED</option>
          <option value="EXPIRED">EXPIRED</option>
          <option value="all">全部</option>
        </select>
      </label>
      <label>
        Request ID
        <input v-model="filters.request_id" class="mono" placeholder="精确匹配" />
      </label>
      <div class="filter-actions">
        <button class="btn" type="submit" :disabled="loading">筛选</button>
      </div>
    </form>

    <div class="stat-grid" v-if="items.length">
      <article class="stat-card">
        <div class="stat-kicker">本页占额</div>
        <div class="stat-value"><span class="mono">{{ items.length }}</span></div>
      </article>
      <article class="stat-card">
        <div class="stat-kicker amt-frozen">冻结合计</div>
        <div class="stat-value amt-frozen money">{{ formatMoney(sumEst) }}</div>
      </article>
      <article class="stat-card">
        <div class="stat-kicker">即将过期</div>
        <div class="stat-value"><span class="mono">{{ expiringSoon }}</span></div>
        <div class="stat-sub">5 分钟内</div>
      </article>
    </div>

    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>模型</th>
            <th class="num">估额</th>
            <th>状态</th>
            <th>过期</th>
            <th>request_id</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!loading && items.length === 0">
            <td colspan="5" class="muted">当前没有占额。试调用成功前会先冻一笔。</td>
          </tr>
          <tr v-for="item in items" :key="item.hold_id">
            <td>
              <div class="mono">{{ item.model || '—' }}</div>
              <div class="muted tiny">{{ tenantName(item.tenant_id) }}</div>
            </td>
            <td class="num money amt-frozen">{{ formatMoney(item.cost_est) }}</td>
            <td><span class="badge" :class="statusClass(item.status)">{{ item.status }}</span></td>
            <td>
              <div>{{ formatTime(item.expire_at) }}</div>
              <div class="muted tiny">{{ remain(item.expire_at, item.status) }}</div>
            </td>
            <td>
              <router-link
                v-if="canUsage && item.request_id"
                class="usage-link mono"
                :to="{ path: '/account-center', query: { section: 'usage', request_id: item.request_id } }"
              >{{ shortId(item.request_id) }}</router-link>
              <span v-else class="mono">{{ shortId(item.request_id) }}</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <div class="pager" v-if="total > 0">
      <span class="muted">第 {{ page }} / {{ pages }} 页</span>
      <div class="actions">
        <button class="btn secondary btn-sm" type="button" :disabled="page <= 1 || loading" @click="goPage(page - 1)">上一页</button>
        <button class="btn secondary btn-sm" type="button" :disabled="page >= pages || loading" @click="goPage(page + 1)">下一页</button>
      </div>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import TenantSelect from '../components/TenantSelect.vue'

const items = ref([])
const tenants = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const loading = ref(false)
const error = ref('')
const filters = reactive({ tenant_id: '', status: '', request_id: '' })

const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const canUsage = computed(() => hasCap('usage.read'))
const pages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))
const sumEst = computed(() => items.value.reduce((n, it) => n + (Number(it.cost_est) || 0), 0))
const expiringSoon = computed(() => items.value.filter((it) => {
  if (it.status !== 'ACTIVE') return false
  const d = new Date(it.expire_at).getTime() - Date.now()
  return d > 0 && d < 5 * 60 * 1000
}).length)

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return String(v || '0.0000')
}

function formatTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function remain(iso, status) {
  if (status !== 'ACTIVE') return ''
  const d = new Date(iso).getTime() - Date.now()
  if (Number.isNaN(d)) return ''
  if (d <= 0) return '已过期，等待回收'
  const sec = Math.round(d / 1000)
  if (sec < 60) return `${sec} 秒后`
  return `${Math.round(sec / 60)} 分钟后`
}

function shortId(id) {
  if (!id) return '—'
  return id.length > 12 ? `${id.slice(0, 8)}…` : id
}

function statusClass(st) {
  if (st === 'ACTIVE') return 'tone-frozen'
  if (st === 'RELEASED') return 'tone-available'
  return 'off'
}

function tenantName(id) {
  const t = tenants.value.find((x) => x.id === id)
  return t ? t.name : '#' + id
}

function query() {
  const q = new URLSearchParams()
  q.set('page', String(page.value))
  q.set('page_size', String(pageSize))
  if (filters.tenant_id) q.set('tenant_id', filters.tenant_id)
  if (filters.status) q.set('status', filters.status)
  if (filters.request_id.trim()) q.set('request_id', filters.request_id.trim())
  return q.toString()
}

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listHolds(query())
    items.value = data.items || []
    total.value = data.total || 0
    page.value = data.page || page.value
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

function applyFilters() {
  page.value = 1
  refresh()
}

function goPage(p) {
  page.value = p
  refresh()
}

onMounted(async () => {
  if (hasCap('tenant.read')) {
    try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
  }
  await refresh()
})
</script>
