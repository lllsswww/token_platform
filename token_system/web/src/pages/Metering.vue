<template>
  <section class="card">
    <p class="lead tight">
      每个格子是租户计量窗口内（默认一小时）某模型、某渠道的合计。点开一行能看到里面的 request_id。这张表只做汇总，不会按格子出账单。
    </p>
    <div v-if="error" class="alert err">{{ error }}</div>

    <form class="filter-board" @submit.prevent="applyFilters">
      <label v-if="canPickTenant">
        租户
        <TenantSelect v-model="filters.tenant_id" :tenants="tenants" clearable empty-label="全部租户" placeholder="全部租户" />
      </label>
      <label>
        模型
        <input v-model="filters.model" placeholder="全部" autocomplete="off" />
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
        开始
        <input v-model="filters.from" type="datetime-local" />
      </label>
      <label>
        结束
        <input v-model="filters.to" type="datetime-local" />
      </label>
      <div class="filter-actions">
        <button class="btn" type="submit" :disabled="loading">筛选</button>
        <button class="btn secondary" type="button" :disabled="loading" @click="resetFilters">重置</button>
        <CsvExportButton filename="计量" :columns="exportColumns" :rows="items" :fetch-page="fetchExportPage" async-kind="metering" :export-filters="exportFilters" date-label="计量窗口开始时间" />
      </div>
    </form>

    <div class="stat-grid usage-stats" v-if="items.length">
      <article class="stat-card">
        <div class="stat-kicker">本页小时桶</div>
        <div class="stat-value"><span class="mono">{{ items.length }}</span></div>
        <div class="stat-sub">共 {{ total }} 个窗口</div>
      </article>
      <article class="stat-card">
        <div class="stat-kicker">本页请求</div>
        <div class="stat-value"><span class="mono">{{ pageRequests }}</span></div>
        <div class="stat-sub">聚合后的次数</div>
      </article>
      <article class="stat-card">
        <div class="stat-kicker">本页 tokens</div>
        <div class="stat-value"><span class="mono">{{ pageTokens }}</span></div>
        <div class="stat-sub">不含金额</div>
      </article>
    </div>

    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>小时窗口</th>
            <th>租户</th>
            <th>模型</th>
            <th>渠道</th>
            <th class="num">请求</th>
            <th class="num">tokens</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!loading && items.length === 0">
            <td colspan="6" class="muted">还没有小时聚合。先完成一次试调用，并确认计量服务在消费。</td>
          </tr>
          <tr
            v-for="item in items"
            :key="item.id"
            :class="{ highlight: openId === item.id }"
            @click="toggle(item)"
          >
            <td>
              <div class="mono">{{ formatHour(item.period_start) }}</div>
              <div class="muted tiny">至 {{ formatHour(item.period_end) }}</div>
            </td>
            <td>{{ item.tenant_name || ('#' + item.tenant_id) }}</td>
            <td class="mono">{{ item.model }}</td>
            <td>{{ item.channel_name || (item.channel_id ? '#' + item.channel_id : '未标注') }}</td>
            <td class="num mono">{{ item.request_count }}</td>
            <td class="num mono">{{ item.total_tokens }}</td>
          </tr>
          <tr v-if="openId && openRecord" class="detail-row">
            <td colspan="6">
              <div class="usage-head">
                <strong>{{ openRecord.request_count }} 次请求</strong>
                <span class="muted">点 request_id 可去用量页核对</span>
                <span v-if="eventsLoading" class="muted">加载中…</span>
              </div>
              <div v-if="eventsError" class="alert err">{{ eventsError }}</div>
              <table v-else>
                <thead>
                  <tr>
                    <th>时间</th>
                    <th>request_id</th>
                    <th class="num">tokens</th>
                    <th class="num">耗时</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-if="events.length === 0">
                    <td colspan="4" class="muted">这个小时桶里暂时没有明细。可能消费者刚写入聚合，或明细已被清理。</td>
                  </tr>
                  <tr v-for="ev in events" :key="ev.request_id">
                    <td>{{ formatTime(ev.created_at) }}</td>
                    <td>
                      <router-link class="usage-link" :to="{ path: '/account-center', query: { section: 'usage', request_id: ev.request_id } }">
                        <span class="mono">{{ ev.request_id }}</span>
                      </router-link>
                    </td>
                    <td class="num mono">{{ ev.total_tokens }}</td>
                    <td class="num mono">{{ ev.latency_ms }} ms</td>
                  </tr>
                </tbody>
              </table>
              <div class="pager" v-if="eventTotal > eventPageSize">
                <span class="muted">明细 {{ eventPage }} / {{ eventPages }}</span>
                <div class="actions">
                  <button class="btn secondary btn-sm" type="button" :disabled="eventPage <= 1" @click="loadEvents(openId, eventPage - 1)">上一页</button>
                  <button class="btn secondary btn-sm" type="button" :disabled="eventPage >= eventPages" @click="loadEvents(openId, eventPage + 1)">下一页</button>
                </div>
              </div>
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
import SearchSelect from '../components/SearchSelect.vue'
import CsvExportButton from '../components/CsvExportButton.vue'
import { channelOptions } from '../select-options'

const exportColumns = [
  { title: '窗口开始', key: 'period_start' },
  { title: '窗口结束', key: 'period_end' },
  { title: '租户', get: (r) => r.tenant_name || `#${r.tenant_id}` },
  { title: '模型', key: 'model' },
  { title: '渠道', get: (r) => r.channel_name || (r.channel_id ? `#${r.channel_id}` : '未标注') },
  { title: '请求数', key: 'request_count' },
  { title: 'tokens', key: 'total_tokens' },
]

const items = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const loading = ref(false)
const error = ref('')
const tenants = ref([])
const channels = ref([])
const openId = ref(0)
const events = ref([])
const eventTotal = ref(0)
const eventPage = ref(1)
const eventPageSize = 20
const eventsLoading = ref(false)
const eventsError = ref('')

const canPickTenant = computed(() => hasCap('tenant.read') && session.data_scope?.type !== 'tenant')
const channelFilterOptions = computed(() => channelOptions(channels.value))
const pages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))
const eventPages = computed(() => Math.max(1, Math.ceil(eventTotal.value / eventPageSize)))
const pageRequests = computed(() => items.value.reduce((n, it) => n + (it.request_count || 0), 0))
const pageTokens = computed(() => items.value.reduce((n, it) => n + (it.total_tokens || 0), 0))
const openRecord = computed(() => items.value.find((it) => it.id === openId.value) || null)

const filters = reactive(emptyFilters())

function emptyFilters() {
  const to = new Date()
  const from = new Date(to.getTime() - 48 * 3600 * 1000)
  return {
    tenant_id: '',
    model: '',
    channel_id: '',
    from: toLocalInput(from),
    to: toLocalInput(to),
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

// Full export. Panel dates replace the page's 开始 / 结束; with no panel dates
// the page's own window is sent as instants, the same way the list reads them.
function exportFilters(win) {
  const query = {}
  if (filters.tenant_id) query.tenant_id = String(filters.tenant_id)
  const model = filters.model.trim()
  if (model) query.model = model
  if (filters.channel_id) query.channel_id = String(filters.channel_id)
  if (win.from || win.to) {
    if (win.from) query.from = win.from
    if (win.to) query.to = win.to
  } else {
    const from = toRFC3339(filters.from)
    const to = toRFC3339(filters.to)
    if (from) query.from = from
    if (to) query.to = to
  }
  return query
}

// One page of the CSV export. The tenant / model / channel filters are the page's;
// the time window is the one chosen in the export panel (by the window's start),
// or, when the panel has no dates, the page's own 开始 / 结束 filter.
function fetchExportPage({ page: pageNo, pageSize: size, from, to }) {
  const q = new URLSearchParams(buildQuery(pageNo, size))
  if (from || to) {
    q.delete('from')
    q.delete('to')
    if (from) q.set('from', from)
    if (to) q.set('to', to)
  }
  return api.listMeteringRecords(q.toString())
}

function buildQuery(nextPage, size = pageSize) {
  const q = new URLSearchParams()
  q.set('page', String(nextPage || page.value))
  q.set('page_size', String(size))
  if (filters.tenant_id) q.set('tenant_id', filters.tenant_id)
  if (filters.model.trim()) q.set('model', filters.model.trim())
  if (filters.channel_id) q.set('channel_id', String(filters.channel_id))
  const from = toRFC3339(filters.from)
  const to = toRFC3339(filters.to)
  if (from) q.set('from', from)
  if (to) q.set('to', to)
  return q.toString()
}

async function loadLookups() {
  if (hasCap('channel.read')) {
    try { channels.value = (await api.listChannels()).items || [] } catch { channels.value = [] }
  }
}

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listMeteringRecords(buildQuery())
    items.value = data.items || []
    total.value = data.total || 0
    page.value = data.page || 1
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

function applyFilters() {
  page.value = 1
  openId.value = 0
  refresh()
}

function resetFilters() {
  Object.assign(filters, emptyFilters())
  page.value = 1
  openId.value = 0
  refresh()
}

function goPage(p) {
  page.value = p
  openId.value = 0
  refresh()
}

async function toggle(item) {
  if (openId.value === item.id) {
    openId.value = 0
    events.value = []
    return
  }
  openId.value = item.id
  await loadEvents(item.id, 1)
}

async function loadEvents(id, nextPage) {
  eventsLoading.value = true
  eventsError.value = ''
  try {
    const q = new URLSearchParams({ page: String(nextPage || 1), page_size: String(eventPageSize) })
    const data = await api.listMeteringRecordEvents(id, q.toString())
    events.value = data.items || []
    eventTotal.value = data.total || 0
    eventPage.value = data.page || 1
  } catch (e) {
    eventsError.value = e.message
  } finally {
    eventsLoading.value = false
  }
}

function formatHour(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getMonth() + 1}/${d.getDate()} ${pad(d.getHours())}:00`
}

function formatTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

onMounted(async () => {
  try {
    await loadLookups()
    await refresh()
  } catch (e) {
    error.value = e.message
  }
})
</script>
