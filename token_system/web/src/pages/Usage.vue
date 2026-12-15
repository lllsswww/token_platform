<template>
  <div v-if="canWindow" class="toolbar">
    <div class="kind-switch" role="tablist" aria-label="用量视图">
      <button type="button" role="tab" :aria-selected="view !== 'window'" :class="{ 'is-on': view !== 'window' }" @click="view = 'requests'">请求明细</button>
      <button type="button" role="tab" :aria-selected="view === 'window'" :class="{ 'is-on': view === 'window' }" @click="view = 'window'">按窗口</button>
    </div>
  </div>
  <Metering v-if="canWindow && view === 'window'" />
  <section v-else class="card">
    <div v-if="error" class="alert err">{{ error }}</div>

    <form class="filter-board" @submit.prevent="applyFilters">
      <label v-if="canPickTenant">
        租户
        <TenantSelect v-model="filters.tenant_id" :tenants="tenants" clearable empty-label="全部租户" placeholder="全部租户" />
      </label>
      <label v-else-if="scopedTenantName">
        租户
        <input :value="scopedTenantName" disabled />
      </label>
      <label v-if="canFilterMember">
        成员
        <select v-model="filters.member">
          <option value="">全部成员</option>
          <option v-for="m in memberOptions" :key="m.user_id" :value="String(m.user_id)">{{ m.display_name || m.email || m.user_id }}</option>
        </select>
      </label>
      <label>
        模型
        <SearchSelect
          v-model="filters.model"
          :options="modelFilterOptions"
          placeholder="全部模型"
          search-placeholder="搜索或输入模型名"
          clearable
          empty-label="全部模型"
          allow-custom
        />
      </label>
      <label>
        渠道
        <SearchSelect
          v-if="channels.length"
          v-model="filters.channel_id"
          :options="channelFilterOptions"
          placeholder="全部渠道"
          search-placeholder="搜索渠道"
          clearable
          empty-label="全部渠道"
        />
        <input v-else v-model="filters.channel_id" placeholder="渠道 ID" inputmode="numeric" />
      </label>
      <label>
        开始时间
        <input v-model="filters.from" type="datetime-local" />
      </label>
      <label>
        结束时间
        <input v-model="filters.to" type="datetime-local" />
      </label>
      <label class="filter-span">
        Request ID
        <input v-model="filters.request_id" class="mono" placeholder="精确匹配" autocomplete="off" />
      </label>
      <div class="filter-actions">
        <button class="btn" type="submit" :disabled="loading">筛选</button>
        <button class="btn secondary" type="button" :disabled="loading" @click="resetFilters">重置</button>
        <CsvExportButton filename="用量明细" :columns="exportColumns" :rows="items" :fetch-page="fetchExportPage" date-label="请求时间" />
      </div>
    </form>

    <div class="table-wrap" v-if="!hideSummary && summary.length">
      <table class="data">
        <thead>
          <tr>
            <th>成员</th>
            <th class="num">本月请求</th>
            <th class="num">本月 tokens</th>
            <th class="num">已计入预算</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in shownSummary" :key="row.user_id">
            <td>
              <div>{{ row.name || row.email || ('用户 #' + row.user_id) }}</div>
              <div v-if="row.email && row.name !== row.email" class="muted tiny">{{ row.email }}</div>
            </td>
            <td class="num mono">{{ row.requests }}</td>
            <td class="num mono">{{ row.tokens }}</td>
            <td class="num">{{ row.budget_set ? money(row.spent) : '未设上限' }}</td>
          </tr>
        </tbody>
      </table>
      <p class="muted tiny">{{ summaryMonth }} 自然月。金额只统计已经计入该成员预算的花费，未绑定持有人的调用不摊进成员。</p>
    </div>

    <div class="stat-grid usage-stats" v-if="items.length">
      <article class="stat-card">
        <div class="stat-kicker">本页请求</div>
        <div class="stat-value"><span class="mono">{{ items.length }}</span></div>
        <div class="stat-sub">共 {{ total }} 条</div>
      </article>
      <article class="stat-card">
        <div class="stat-kicker">本页 tokens</div>
        <div class="stat-value"><span class="mono">{{ pageTokens }}</span></div>
        <div class="stat-sub">prompt {{ pagePrompt }} · completion {{ pageCompletion }}</div>
      </article>
      <article class="stat-card">
        <div class="stat-kicker">平均耗时</div>
        <div class="stat-value"><span class="mono">{{ avgLatency }}</span><span class="stat-den">ms</span></div>
        <div class="stat-sub">仅统计本页</div>
      </article>
    </div>

    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>时间</th>
            <th>租户</th>
            <th>持有人</th>
            <th>模型</th>
            <th>渠道</th>
            <th class="num">tokens</th>
            <th class="num">耗时</th>
            <th>request_id</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!loading && items.length === 0">
            <td colspan="8" class="muted">这段时间没有用量。成功的试调用会出现在这里。</td>
          </tr>
          <tr
            v-for="item in items"
            :key="item.request_id"
            :class="{ highlight: item.request_id === highlightId }"
            @click="toggle(item.request_id)"
          >
            <td>
              <div>{{ formatTime(item.created_at) }}</div>
              <div class="muted tiny">{{ formatRelative(item.created_at) }}</div>
            </td>
            <td>
              <div>{{ item.tenant_name || (item.tenant_id ? ('#' + item.tenant_id) : '平台资源') }}</div>
              <div class="muted tiny mono" v-if="item.token_prefix">sk-{{ item.token_prefix }}…</div>
            </td>
            <td>{{ holderText(item) }}</td>
            <td class="mono">{{ item.model }}</td>
            <td>{{ item.channel_name || (item.channel_id ? '#' + item.channel_id : '—') }}</td>
            <td class="num">
              <div class="mono">{{ item.total_tokens }}</div>
              <div class="token-bar" v-if="item.total_tokens > 0">
                <span :style="{ width: tokenPct(item.prompt_tokens, item.total_tokens) + '%' }"></span>
              </div>
              <div class="muted tiny">{{ item.prompt_tokens }} + {{ item.completion_tokens }}</div>
              <span v-if="item.usage_incomplete" class="badge warn">用量未回传</span>
              <span v-if="hasCompute(item)" class="badge tone-available">GPU 时长</span>
              <span v-if="hasSteps(item)" class="badge tone-available">{{ stepLabel(item) }}</span>
            </td>
            <td class="num mono">{{ item.latency_ms }}</td>
            <td>
              <button
                class="btn link mono rid"
                type="button"
                :title="copied === item.request_id ? '已复制' : '复制 request_id'"
                @click.stop="copyId(item.request_id)"
              >{{ shortId(item.request_id) }}</button>
            </td>
          </tr>
          <tr v-if="openId && openItem" class="detail-row">
            <td colspan="8">
              <div class="usage-detail">
                <div><span class="muted">prompt</span> <span class="mono">{{ openItem.prompt_tokens }}</span></div>
                <div><span class="muted">completion</span> <span class="mono">{{ openItem.completion_tokens }}</span></div>
                <div><span class="muted">total</span> <span class="mono">{{ openItem.total_tokens }}</span></div>
                <div><span class="muted">HTTP</span> <span class="mono">{{ openItem.status_code }}</span></div>
                <div v-if="openItem.source_ip"><span class="muted">IP</span> <span class="mono">{{ openItem.source_ip }}</span></div>
                <div class="span2">
                  <span class="muted">request_id</span>
                  <span class="mono"> {{ openItem.request_id }}</span>
                  <router-link v-if="canTrace" class="usage-link" :to="{ path: '/traces', query: { request_id: openItem.request_id } }">时间线</router-link>
                </div>
              </div>
              <pre class="result extra-json" v-if="openItem.extra_usage">{{ prettyExtra(openItem.extra_usage) }}</pre>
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
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import { hasCap, session } from '../auth'
import TenantSelect from '../components/TenantSelect.vue'
import SearchSelect from '../components/SearchSelect.vue'
import CsvExportButton from '../components/CsvExportButton.vue'
import { dateTimeText, inclusiveWindow, overrideWindow } from '../export-range'
import { channelOptions, stringOptions } from '../select-options'
import Metering from './Metering.vue'

const props = defineProps({
  hideSummary: { type: Boolean, default: false },
})

const route = useRoute()
const router = useRouter()
const items = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const loading = ref(false)
const error = ref('')
const tenants = ref([])
const channels = ref([])
const openId = ref('')
const copied = ref('')
const highlightId = ref('')
const memberOptions = ref([])
const summary = ref([])
const summaryMonth = ref('')

const canWindow = computed(() => hasCap('metering.read'))
const view = ref('requests')
const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const canFilterMember = computed(() => hasCap('member.read'))
const canTrace = computed(() => hasCap('trace.read'))
const scopedTenantName = computed(() => {
  if (session.data_scope?.type !== 'tenant') return ''
  const hit = tenants.value.find((t) => t.id === session.data_scope.tenant_id)
  return hit ? hit.name : `租户 #${session.data_scope.tenant_id}`
})

const filters = reactive(emptyFilters())

const pages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))
const pageTokens = computed(() => items.value.reduce((n, it) => n + (it.total_tokens || 0), 0))
const pagePrompt = computed(() => items.value.reduce((n, it) => n + (it.prompt_tokens || 0), 0))
const pageCompletion = computed(() => items.value.reduce((n, it) => n + (it.completion_tokens || 0), 0))
const avgLatency = computed(() => {
  if (!items.value.length) return 0
  const sum = items.value.reduce((n, it) => n + (it.latency_ms || 0), 0)
  return Math.round(sum / items.value.length)
})
const modelHints = computed(() => [...new Set(items.value.map((it) => it.model).filter(Boolean))])
const modelFilterOptions = computed(() => stringOptions(modelHints.value))
const channelFilterOptions = computed(() => channelOptions(channels.value))
const openItem = computed(() => items.value.find((it) => it.request_id === openId.value) || null)

function emptyFilters() {
  const to = new Date()
  const from = new Date(to.getTime() - 7 * 24 * 3600 * 1000)
  return {
    tenant_id: '',
    model: '',
    channel_id: '',
    from: toLocalInput(from),
    to: toLocalInput(to),
    request_id: '',
    member: '',
  }
}

function toLocalInput(d) {
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function toRFC3339(local) {
  if (!local) return ''
  const d = new Date(local)
  if (Number.isNaN(d.getTime())) return ''
  return d.toISOString()
}

function buildQuery(nextPage) {
  const q = new URLSearchParams()
  q.set('page', String(nextPage || page.value))
  q.set('page_size', String(pageSize))
  if (filters.tenant_id) q.set('tenant_id', filters.tenant_id)
  if (filters.model.trim()) q.set('model', filters.model.trim())
  if (filters.channel_id) q.set('channel_id', String(filters.channel_id))
  if (filters.request_id.trim()) q.set('request_id', filters.request_id.trim())
  if (filters.member) q.set('owner_user_id', String(filters.member))
  const from = toRFC3339(filters.from)
  const to = toRFC3339(filters.to)
  if (from) q.set('from', from)
  if (to) q.set('to', to)
  return q.toString()
}

// CSV export. The request-detail table only (not the member summary above it);
// `extra_usage` (nested JSON) is not flattened into the file.
const exportColumns = [
  { title: '时间', get: (r) => dateTimeText(r.created_at) },
  { title: '租户', get: (r) => r.tenant_name || (r.tenant_id ? `#${r.tenant_id}` : '平台资源') },
  { title: '持有人', get: (r) => holderText(r) },
  { title: 'API Key', get: (r) => (r.token_prefix ? `sk-${r.token_prefix}…` : '') },
  { title: '模型', key: 'model' },
  { title: '渠道', get: (r) => r.channel_name || (r.channel_id ? `#${r.channel_id}` : '') },
  { title: '输入 tokens', key: 'prompt_tokens' },
  { title: '输出 tokens', key: 'completion_tokens' },
  { title: '总 tokens', key: 'total_tokens' },
  { title: '耗时(ms)', key: 'latency_ms' },
  { title: 'HTTP 状态', key: 'status_code' },
  { title: '用量不完整', key: 'usage_incomplete' },
  { title: 'request_id', key: 'request_id' },
]

// One page of the export: the page's tenant / member / model / channel /
// request_id filters, and the time window chosen in the export panel (or, with
// no date there, the page's own 开始 / 结束). Usage reads `to` as inclusive.
function fetchExportPage({ page: pageNo, pageSize: size, from, to }) {
  const q = new URLSearchParams(buildQuery(pageNo))
  q.set('page_size', String(size))
  overrideWindow(q, inclusiveWindow({ from, to }))
  return api.listUsage(q.toString())
}

async function loadLookups() {
  // The filter box searches. A tenant account only needs its own name, looked up
  // by id, not the whole table.
  if (session.data_scope?.type === 'tenant' && session.data_scope.tenant_id && hasCap('tenant.read')) {
    try {
      const data = await api.listTenants({ page: 1, page_size: 20, q: String(session.data_scope.tenant_id) })
      const id = session.data_scope.tenant_id
      tenants.value = (data?.items || []).filter((t) => String(t.id) === String(id))
    } catch { tenants.value = [] }
  }
  if (hasCap('channel.read')) {
    try { channels.value = (await api.listChannels()).items || [] } catch { channels.value = [] }
  }
  if (canFilterMember.value) {
    try { memberOptions.value = (await api.listMembers()).items || [] } catch { memberOptions.value = [] }
  }
}

const shownSummary = computed(() => {
  if (!filters.member) return summary.value
  return summary.value.filter((row) => String(row.user_id) === String(filters.member))
})

function money(v) {
  const n = Number(v)
  if (!Number.isFinite(n)) return v || '—'
  return n.toLocaleString('zh-CN', { minimumFractionDigits: 2, maximumFractionDigits: 2 })
}

async function loadSummary() {
  if (props.hideSummary) {
    summary.value = []
    return
  }
  try {
    const q = new URLSearchParams()
    if (filters.tenant_id) q.set('tenant_id', String(filters.tenant_id))
    const data = await api.listMemberUsage(q.toString())
    summary.value = data.items || []
    summaryMonth.value = data.month || ''
  } catch {
    summary.value = []
  }
}

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listUsage(buildQuery())
    items.value = data.items || []
    total.value = data.total || 0
    page.value = data.page || 1
    if (highlightId.value && items.value.some((it) => it.request_id === highlightId.value)) {
      openId.value = highlightId.value
    }
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

function applyFromRoute() {
  const rid = String(route.query.request_id || '').trim()
  filters.request_id = rid
  highlightId.value = rid
  if (rid) {
    filters.from = ''
    filters.to = ''
  }
  filters.member = String(route.query.member || '').trim()
}

function applyFilters() {
  page.value = 1
  highlightId.value = filters.request_id.trim()
  const q = { section: 'usage' }
  if (filters.request_id.trim()) q.request_id = filters.request_id.trim()
  if (filters.member) q.member = String(filters.member)
  router.replace({ path: '/account-center', query: q })
  refresh()
  if (!props.hideSummary) loadSummary()
}

function resetFilters() {
  Object.assign(filters, emptyFilters())
  highlightId.value = ''
  openId.value = ''
  page.value = 1
  router.replace({ path: '/account-center', query: { section: 'usage' } })
  refresh()
  if (!props.hideSummary) loadSummary()
}

function goPage(p) {
  page.value = p
  refresh()
}

function toggle(id) {
  openId.value = openId.value === id ? '' : id
}

function shortId(id) {
  if (!id) return '—'
  return id.length > 12 ? `${id.slice(0, 8)}…` : id
}

async function copyId(id) {
  try {
    await navigator.clipboard.writeText(id)
    copied.value = id
  } catch {
    copied.value = ''
  }
}

function holderText(item) {
  if (!item.owner_user_id) return '未分配'
  return item.owner_name || `用户 #${item.owner_user_id}`
}

function formatTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

function formatRelative(iso) {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  const diff = Date.now() - d.getTime()
  const min = Math.round(diff / 60000)
  if (min < 1) return '刚刚'
  if (min < 60) return `${min} 分钟前`
  const hr = Math.round(min / 60)
  if (hr < 24) return `${hr} 小时前`
  return `${Math.round(hr / 24)} 天前`
}

function tokenPct(part, total) {
  if (!total) return 0
  return Math.max(4, Math.round((part / total) * 100))
}

function prettyExtra(raw) {
  if (!raw) return ''
  try {
    return JSON.stringify(typeof raw === 'string' ? JSON.parse(raw) : raw, null, 2)
  } catch {
    return String(raw)
  }
}

function hasCompute(item) {
  const extra = item?.extra_usage
  if (!extra) return false
  const obj = typeof extra === 'string' ? (() => { try { return JSON.parse(extra) } catch { return null } })() : extra
  return !!(obj && obj.compute_usage && obj.compute_usage.instance_id)
}

function extraObj(item) {
  const extra = item?.extra_usage
  if (!extra) return null
  return typeof extra === 'string' ? (() => { try { return JSON.parse(extra) } catch { return null } })() : extra
}

function hasSteps(item) {
  const obj = extraObj(item)
  return !!(obj && (obj.step_count || (obj.steps && obj.steps.length)))
}

function stepLabel(item) {
  const obj = extraObj(item) || {}
  const n = obj.step_count || (obj.steps && obj.steps.length) || 0
  return n ? `${n} 步` : '多步'
}

watch(() => `${route.query.request_id || ''}|${route.query.member || ''}`, () => {
  applyFromRoute()
  refresh()
})

onMounted(async () => {
  applyFromRoute()
  try {
    await loadLookups()
    const jobs = [refresh()]
    if (!props.hideSummary) jobs.push(loadSummary())
    await Promise.all(jobs)
  } catch (e) {
    error.value = e.message
  }
})
</script>
