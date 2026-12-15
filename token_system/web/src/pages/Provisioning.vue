<template>
  <div v-if="platformView" class="toolbar">
    <div class="kind-switch" role="tablist" aria-label="开通页面">
      <button type="button" role="tab" :aria-selected="panel !== 'instances'" :class="{ 'is-on': panel !== 'instances' }" @click="panel = 'jobs'">开通任务</button>
      <button type="button" role="tab" :aria-selected="panel === 'instances'" :class="{ 'is-on': panel === 'instances' }" @click="panel = 'instances'">资源实例</button>
    </div>
  </div>
  <ResourceOverview v-if="platformView && panel === 'instances'" embedded @show-jobs="panel = 'jobs'" />
  <template v-else>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">进行中</div>
      <div class="hero-money" data-stat="running">{{ cards.running }}</div>
      <p class="muted tiny">支付成功后自动开通。失败会回滚并留下原因。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">已开通</div>
      <div class="hero-money amt-available" data-stat="active">{{ cards.active }}</div>
      <p class="muted tiny">全部成功才交付。回滚失败会停在部分回滚，补偿完成前不能再开通。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">失败 / 已回滚</div>
      <div class="hero-money" :class="{ 'amt-frozen': cards.failed }" data-stat="failed">{{ cards.failed }}</div>
      <p class="muted tiny">看清原因后再重试，不会对同一订单新建第二份任务。统计的是全部任务，与下面的筛选和分页无关。</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err" role="alert" data-list-error>{{ error }}</div>

    <form class="prov-filters" data-filters @submit.prevent="apply">
      <div class="prov-chips" role="group" aria-label="状态（可多选）">
        <button
          v-for="s in JOB_STATUSES"
          :key="s"
          type="button"
          class="chip"
          :class="{ 'prov-chip-on': filters.statuses.includes(s) }"
          :aria-pressed="filters.statuses.includes(s)"
          :data-status-chip="s"
          @click="toggleStatus(s)"
        >
          {{ jobLabel(s) }}
        </button>
      </div>
      <div class="toolbar">
        <label v-if="canPickTenant" class="inline-filter">
          租户
          <TenantSelect v-model="filters.tenant_id" :tenants="tenants" clearable empty-label="全部租户" placeholder="全部租户" />
        </label>
        <label class="inline-filter">
          创建于
          <input v-model="filters.from" type="date" data-filter-from aria-label="开始日期" />
          <span class="muted">至</span>
          <input v-model="filters.to" type="date" data-filter-to aria-label="结束日期" />
        </label>
        <label class="inline-filter">
          <input v-model="filters.q" type="search" placeholder="订单号或任务号" data-filter-q aria-label="订单号或任务号" />
        </label>
        <button class="btn btn-sm" type="submit" :disabled="loading" data-apply>筛选</button>
        <button class="btn secondary btn-sm" type="button" :disabled="loading" data-reset @click="reset">重置</button>
        <button class="btn secondary btn-sm" type="button" :disabled="loading" data-refresh @click="refreshAll">刷新</button>
        <CsvExportButton filename="开通任务" :columns="exportColumns" :rows="items" :fetch-page="fetchExportPage" async-kind="provisioning" :export-filters="exportFilters" />
      </div>
      <p v-if="filterError" class="danger-text tiny" data-filter-error>{{ filterError }}</p>
    </form>

    <div v-if="canBatch && selected.length" class="prov-batch" data-batch-bar>
      <span>已选 {{ selected.length }} 个失败任务（一次最多 {{ MAX_BATCH_RETRY }} 个）</span>
      <button class="btn btn-sm" type="button" :disabled="batching" data-batch-retry @click="batchRetry">
        {{ batching ? '重试中…' : '批量重试' }}
      </button>
      <button class="btn secondary btn-sm" type="button" :disabled="batching" @click="selected = []">取消选择</button>
    </div>

    <div v-if="!items.length && !loading" class="empty-board" style="padding:28px 8px;" data-empty>
      <p v-if="filtered" class="lead">没有符合条件的开通任务。可以放宽筛选，或点「重置」。</p>
      <p v-else class="lead">还没有开通任务。从商品广场下单并确认支付后会出现在这里。</p>
    </div>

    <div v-else class="table-wrap">
      <table class="prov-table">
        <thead>
          <tr>
            <th v-if="canBatch" class="prov-check">
              <input type="checkbox" aria-label="选择本页可重试的任务" data-select-all :checked="allSelected" :disabled="!retryableRows.length || batching" @change="toggleAll" />
            </th>
            <th>任务号</th>
            <th>订单号</th>
            <th v-if="!portal">租户</th>
            <th>状态</th>
            <th>商品</th>
            <th>耗时</th>
            <th class="num">重试</th>
            <th>更新时间</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in items" :key="row.provisioning_id" data-job-row :data-job="row.provisioning_id" :class="{ highlight: detail && detail.provisioning_id === row.provisioning_id }">
            <td v-if="canBatch" class="prov-check">
              <input
                v-if="canRetry(row)"
                type="checkbox"
                :aria-label="`选择 ${row.provisioning_id}`"
                data-select
                :checked="selected.includes(row.provisioning_id)"
                :disabled="batching"
                @change="toggleRow(row)"
              />
            </td>
            <td class="mono">{{ row.provisioning_id }}</td>
            <td class="mono">{{ row.order_id }}</td>
            <td v-if="!portal" data-tenant>{{ tenantName(row.tenant_id) }}</td>
            <td>
              <span class="badge" :class="jobClass(row.status)" data-status>{{ jobLabel(row.status) }}</span>
              <div v-if="row.rollback_reason" class="danger-text tiny prov-reason" :title="row.rollback_reason">{{ row.rollback_reason }}</div>
            </td>
            <td class="prov-sku" data-sku>{{ skuSummary(row) || '—' }}</td>
            <td data-duration>{{ durationText(row) || '—' }}</td>
            <td class="num" data-retry-count>{{ row.retry_count }}</td>
            <td class="muted tiny">{{ formatTime(row.updated_at) }}</td>
            <td>
              <div class="actions">
                <button class="btn secondary btn-sm" type="button" data-open-detail @click="openDetail(row)">详情</button>
                <Can cap="provisioning.retry">
                  <button v-if="!portal && canRetry(row)" class="btn btn-sm" type="button" data-retry :disabled="busy === row.provisioning_id || batching" @click="retry(row)">重试</button>
                </Can>
                <Can cap="resource.force_release">
                  <button v-if="!portal && canOfferJobForceRelease(row)" class="btn danger btn-sm" type="button" data-force-release :disabled="busy === row.provisioning_id || batching" @click="startForce(row)">强制释放</button>
                </Can>
                <Can cap="provisioning.release">
                  <button v-if="portal && row.status === 'ACTIVE' && hasRunning(row)" class="btn secondary btn-sm" type="button" data-release :disabled="busy === row.provisioning_id" @click="release(row)">释放资源</button>
                </Can>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-if="total > 0" class="pager" data-pager>
      <span class="muted">共 <span data-total>{{ total }}</span> 条 · 第 {{ page }} / {{ pages }} 页</span>
      <div class="actions">
        <router-link v-if="portal" class="usage-link" to="/resources">我的资源</router-link>
        <button class="btn secondary btn-sm" type="button" data-prev :disabled="page <= 1 || loading" @click="goPage(page - 1)">上一页</button>
        <button class="btn secondary btn-sm" type="button" data-next :disabled="page >= pages || loading" @click="goPage(page + 1)">下一页</button>
      </div>
    </div>
    <p v-else-if="portal" class="muted tiny"><router-link class="usage-link" to="/resources">我的资源</router-link></p>
  </section>

  <FormModal
    :open="!!detail"
    title="开通任务详情"
    label="开通任务详情"
    wide
    :guard="false"
    data-drawer
    @close="closeDetail"
  >
      <p v-if="detailError" class="alert err" role="alert" data-detail-error>{{ detailError }}</p>
      <p v-if="detailLoading" class="muted tiny">正在读取详情…</p>

      <div class="prov-detail-top">
        <span class="badge" :class="jobClass(detail.status)" data-detail-status>{{ jobLabel(detail.status) }}</span>
        <span class="mono tiny">{{ detail.provisioning_id }}</span>
      </div>
      <p v-if="detail.rollback_reason" class="alert err" data-detail-reason>{{ detail.rollback_reason }}</p>

      <dl class="prov-dl">
        <dt>订单号</dt><dd class="mono">{{ detail.order_id }}</dd>
        <template v-if="!portal"><dt>租户</dt><dd>{{ tenantName(detail.tenant_id) }}</dd></template>
        <template v-if="!portal && detail.cluster_ref"><dt>集群</dt><dd class="mono" data-detail-cluster>{{ detail.cluster_ref }}</dd></template>
        <dt>重试次数</dt><dd data-detail-retry>{{ detail.retry_count }}</dd>
        <dt>创建时间</dt><dd>{{ formatFullTime(detail.created_at) || '—' }}</dd>
        <dt>开始时间</dt><dd data-detail-started>{{ formatFullTime(detail.started_at) || '—' }}</dd>
        <dt>结束时间</dt><dd data-detail-finished>{{ formatFullTime(detail.finished_at) || (detail.started_at ? '进行中' : '—') }}</dd>
        <dt>耗时</dt><dd>{{ durationText(detail) || '—' }}</dd>
      </dl>

      <h3 class="prov-h">开通计划</h3>
      <p v-if="!detailPlan.length" class="muted tiny" data-detail-no-plan>没有计划内容。</p>
      <table v-else class="price-table" data-detail-plan>
        <thead><tr><th>商品</th><th>类型</th><th class="num">数量</th></tr></thead>
        <tbody>
          <tr v-for="(it, i) in detailPlan" :key="i" data-plan-row>
            <td>{{ it.name || it.sku_code }}<span v-if="it.auto_bound" class="muted tiny"> · 自动补齐</span><div class="muted tiny mono">{{ it.sku_code }}</div></td>
            <td>{{ resourceTypeLabel(it.resource_type) }}</td>
            <td class="num">{{ it.quantity || 1 }}</td>
          </tr>
        </tbody>
      </table>

      <h3 class="prov-h">开通步骤</h3>
      <p v-if="!detailLoading && !detailSteps.length" class="muted tiny" data-detail-no-steps>这次开通没有步骤记录。</p>
      <table v-else-if="detailSteps.length" class="price-table" data-detail-steps>
        <thead><tr><th>步骤</th><th>状态</th><th>耗时</th><th>补偿</th></tr></thead>
        <tbody>
          <tr v-for="st in detailSteps" :key="`${st.attempt}-${st.seq}`" data-step-row :data-step-type="st.resource_type || st.kind" :data-step-attempt="st.attempt">
            <td>
              {{ stepTitle(st) }}<span v-if="detailHasRetry && st.attempt > 0" class="muted tiny"> · 第 {{ st.attempt + 1 }} 次</span>
              <div v-if="st.error_message" class="danger-text tiny" data-step-error>{{ st.error_message }}</div>
              <div v-if="st.compensate_error" class="danger-text tiny" data-step-compensate-error>补偿：{{ st.compensate_error }}</div>
            </td>
            <td><span class="badge" :class="stepClass(st.status)" data-step-status>{{ stepStatusLabel(st.status) }}</span></td>
            <td data-step-duration>{{ stepDuration(st) || '—' }}</td>
            <td data-step-compensate>{{ compensateLabel(st.compensate_status) || '—' }}</td>
          </tr>
        </tbody>
      </table>

      <h3 class="prov-h">实例</h3>
      <p v-if="!detailInstances.length" class="muted tiny" data-detail-no-instances>还没有创建实例。</p>
      <table v-else class="price-table" data-detail-instances>
        <thead><tr><th>实例</th><th>类型</th><th>状态</th></tr></thead>
        <tbody>
          <tr v-for="inst in detailInstances" :key="inst.instance_id" data-instance-row>
            <td>{{ inst.sku_name || inst.sku_code }}<div class="muted tiny mono">{{ inst.instance_id }}</div></td>
            <td>{{ resourceTypeLabel(inst.resource_type) }}</td>
            <td><span class="badge" :class="inst.status === 'RUNNING' ? 'on' : inst.status === 'FAILED' ? 'danger-badge' : 'warn'">{{ instanceLabel(inst.status) }}</span></td>
          </tr>
        </tbody>
      </table>

      <div class="actions prov-detail-actions">
        <Can cap="provisioning.retry">
          <button v-if="!portal && canRetry(detail)" class="btn btn-sm" type="button" data-detail-retry-btn :disabled="busy === detail.provisioning_id" @click="retry(detail)">重试</button>
        </Can>
        <Can cap="resource.force_release">
          <button v-if="!portal && canOfferJobForceRelease(detail)" class="btn danger btn-sm" type="button" data-detail-force-release :disabled="busy === detail.provisioning_id" @click="startForce(detail)">强制释放</button>
        </Can>
        <Can cap="provisioning.release">
          <button v-if="portal && detail.status === 'ACTIVE' && hasRunning(detail)" class="btn secondary btn-sm" type="button" :disabled="busy === detail.provisioning_id" @click="release(detail)">释放资源</button>
        </Can>
      </div>
    <template #footer>
      <button class="btn secondary btn-sm" type="button" data-close-detail @click="closeDetail">关闭</button>
    </template>
  </FormModal>

  <ForceReleaseDialog v-if="force" :target="force" @close="force = null" @done="forceDone" />
  </template>
</template>

<script setup>
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import { failWhen, usePolling } from '../composables/usePolling'
import { provisioningEventsPath, watchProvisioningEvents } from '../provisioning-events'
import Can from '../components/Can.vue'
import FormModal from '../components/FormModal.vue'
import CsvExportButton from '../components/CsvExportButton.vue'
import ForceReleaseDialog from '../components/ForceReleaseDialog.vue'
import ResourceOverview from './ResourceOverview.vue'
import TenantSelect from '../components/TenantSelect.vue'
import { canOfferJobForceRelease } from '../force-release'
import { dateTimeText } from '../export-range'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'
import {
  BATCH_RETRY_CONCURRENCY, JOB_STATUSES, MAX_BATCH_RETRY, PAGE_SIZE,
  buildQuery, canRetry, compensateLabel, durationText, filterProblem, formatFullTime, formatTime, instanceLabel, isInProgress,
  jobClass, jobLabel, needsPolling, pageCount, planItems, resourceTypeLabel, runLimited, skuSummary, statsCards,
  stepClass, stepDuration, stepStatusLabel, stepTitle,
} from '../provisioning-view'

const { ask } = useConfirm()
const platformView = computed(() => session.data_scope?.type !== 'tenant')
const panel = ref('jobs')
const toast = useToast()

const portal = computed(() => session.data_scope?.type === 'tenant')
const canPickTenant = computed(() => !portal.value && hasCap('tenant.read'))
const canBatch = computed(() => !portal.value && hasCap('provisioning.retry'))

const emptyFilters = () => ({ statuses: [], tenant_id: '', q: '', from: '', to: '' })
const filters = reactive(emptyFilters()) // what the form shows
const applied = ref(emptyFilters()) // what the list was last loaded with
const filterError = ref('')
const page = ref(1)

const items = ref([])
const total = ref(0)
const stats = ref(null)
const tenants = ref([])
const loading = ref(false)
const error = ref('')
const busy = ref('')
const batching = ref(false)
const selected = ref([])

const cards = computed(() => statsCards(stats.value))
const pages = computed(() => pageCount(total.value, PAGE_SIZE))
const filtered = computed(() => {
  const f = applied.value
  return !!(f.statuses.length || f.tenant_id || f.q.trim() || f.from || f.to)
})
const retryableRows = computed(() => items.value.filter(canRetry))
// "all" means everything the cap allows: with more than 10 retryable rows on
// the page the header box is ticked at 10, so the next click clears it.
const allSelected = computed(() => retryableRows.value.length > 0 && selected.value.length >= Math.min(MAX_BATCH_RETRY, retryableRows.value.length))

const exportColumns = computed(() => [
  { title: '开通任务', key: 'provisioning_id' },
  { title: '订单', key: 'order_id' },
  ...(portal.value ? [] : [{ title: '租户', get: (r) => tenantName(r.tenant_id) }]),
  { title: '状态', get: (r) => jobLabel(r.status) },
  { title: '商品', get: (r) => skuSummary(r, 99) },
  { title: '耗时', get: (r) => durationText(r) },
  { title: '重试次数', key: 'retry_count' },
  { title: '失败原因', key: 'rollback_reason' },
  { title: '实例', get: (r) => (r.instances || []).map((i) => `${i.sku_code}:${i.status}`).join('; ') },
  { title: '创建时间', get: (r) => dateTimeText(r.created_at) },
  { title: '开始', key: 'started_at' },
  { title: '结束', key: 'finished_at' },
])

function tenantName(id) {
  const t = tenants.value.find((x) => Number(x.id) === Number(id))
  return t?.name || `#${id}`
}
function hasRunning(row) {
  return (row.instances || []).some((x) => x.status && x.status !== 'RELEASED')
}

// --- loading ---------------------------------------------------------------

let listSeq = 0
async function loadList() {
  const mine = ++listSeq
  loading.value = true
  try {
    const data = await api.listProvisioning(buildQuery(applied.value, page.value, PAGE_SIZE))
    if (mine !== listSeq) return
    items.value = data.items || []
    total.value = Number(data.total ?? items.value.length)
    // rows were deleted or filtered away under the current page: go back to the last one
    if (!items.value.length && total.value > 0 && page.value > pageCount(total.value, PAGE_SIZE)) {
      page.value = pageCount(total.value, PAGE_SIZE)
      loading.value = false
      return loadList()
    }
    // the selection only keeps rows that are still on screen and still retryable
    const ok = new Set(items.value.filter(canRetry).map((r) => r.provisioning_id))
    selected.value = selected.value.filter((id) => ok.has(id))
  } finally {
    if (mine === listSeq) loading.value = false
  }
}

// Full export of the applied filters. Panel dates replace the page's 创建于.
function exportFilters(win) {
  const q = new URLSearchParams(buildQuery(applied.value, 1, 1))
  q.delete('page')
  q.delete('page_size')
  if (win.from || win.to) {
    q.delete('from')
    q.delete('to')
    if (win.from) q.set('from', win.from)
    if (win.to) q.set('to', win.to)
  }
  const query = {}
  for (const [key, value] of q.entries()) query[key] = value
  return query
}

// One page of the CSV export: the page's applied status / tenant / search
// filters, with the time window of the export panel when it has dates, else the
// page's own 创建于 dates.
function fetchExportPage({ page: pageNo, pageSize: size, from, to }) {
  const q = new URLSearchParams(buildQuery(applied.value, pageNo, size))
  if (from || to) {
    q.delete('from')
    q.delete('to')
    if (from) q.set('from', from)
    if (to) q.set('to', to)
  }
  return api.listProvisioning(q.toString())
}

async function loadStats() {
  stats.value = await api.provisioningStats()
}

// refreshAll reloads the page of rows, the three cards and, when it is open,
// the drawer. It does not throw: a failure is shown in the banner, and the
// poller (through failWhen) sees it and backs off.
async function refreshAll() {
  error.value = ''
  const jobs = [loadList(), loadStats()]
  if (detail.value && isInProgress(detail.value.status)) jobs.push(loadDetail(detail.value.provisioning_id, true))
  const results = await Promise.allSettled(jobs)
  const failed = results.find((r) => r.status === 'rejected')
  if (failed) error.value = failed.reason?.message || '读取开通任务失败'
}

async function goPage(n) {
  page.value = Math.min(Math.max(1, n), pages.value)
  selected.value = []
  await refreshAllQuiet()
}

// paging does not need new cards, only the rows
async function refreshAllQuiet() {
  error.value = ''
  try {
    await loadList()
  } catch (e) {
    error.value = e.message
  }
}

function toggleStatus(s) {
  const i = filters.statuses.indexOf(s)
  if (i >= 0) filters.statuses.splice(i, 1)
  else filters.statuses.push(s)
}

async function apply() {
  filterError.value = filterProblem(filters)
  if (filterError.value) return
  applied.value = { ...filters, statuses: [...filters.statuses] }
  page.value = 1
  selected.value = []
  await refreshAll()
}

async function reset() {
  Object.assign(filters, emptyFilters())
  filterError.value = ''
  await apply()
}

// --- polling and push ------------------------------------------------------
// Only while something can still change by itself (a task is PENDING or
// PROVISIONING) and the event stream is not delivering frames. The poller
// already pauses while the tab is hidden. A dropped stream sets sseLive back
// to false, which starts this poll again.
const poll = usePolling(failWhen(refreshAll, () => !!error.value), { interval: 8000, autoStart: false })
const sseLive = ref(false)
const wantPolling = computed(() => needsPolling(stats.value, items.value) && !sseLive.value)
watch(wantPolling, (on) => (on ? poll.start() : poll.stop()), { immediate: true })

let eventWatch = null
function connectEvents() {
  if (eventWatch || (typeof document !== 'undefined' && document.hidden)) return
  eventWatch = watchProvisioningEvents({
    path: () => provisioningEventsPath(items.value),
    onLive: (up) => { sseLive.value = up },
    onJob: (ev) => { applyJobEvent(ev) },
  })
}
function disconnectEvents() {
  eventWatch?.close()
  eventWatch = null
  sseLive.value = false
}
function onPageVisibility() {
  if (document.hidden) disconnectEvents()
  else connectEvents()
}

// A pushed status replaces that row. The list is not reloaded. Stats are,
// because the three cards count every job, not just this page.
async function applyJobEvent(ev) {
  const id = ev?.provisioning_id
  if (!id) return
  try {
    const statuses = applied.value.statuses
    const idx = items.value.findIndex((r) => r.provisioning_id === id)
    if (idx >= 0 && statuses.length && ev.status && !statuses.includes(ev.status)) {
      items.value.splice(idx, 1)
      total.value = Math.max(0, Number(total.value) - 1)
      selected.value = selected.value.filter((x) => x !== id)
    } else if (idx >= 0 && ev.status) {
      items.value[idx] = { ...items.value[idx], status: ev.status }
    }
    const jobs = [loadStats().catch(() => {})]
    if (items.value.some((r) => r.provisioning_id === id)) jobs.push(refreshPushedRow(id))
    if (detail.value?.provisioning_id === id) jobs.push(loadDetail(id, true).catch(() => {}))
    await Promise.all(jobs)
    const ok = new Set(items.value.filter(canRetry).map((r) => r.provisioning_id))
    selected.value = selected.value.filter((x) => ok.has(x))
  } catch {
    // the next event, or the 8s poll if the stream has dropped, fills the gap
  }
}

async function refreshPushedRow(id) {
  const full = await api.getProvisioning(id)
  const i = items.value.findIndex((r) => r.provisioning_id === id)
  if (i < 0 || !full) return
  const statuses = applied.value.statuses
  if (statuses.length && full.status && !statuses.includes(full.status)) {
    items.value.splice(i, 1)
    total.value = Math.max(0, Number(total.value) - 1)
    return
  }
  items.value[i] = full
}

// --- detail drawer ---------------------------------------------------------

const detail = ref(null)
const detailLoading = ref(false)
const detailError = ref('')
const detailPlan = computed(() => planItems(detail.value))
const detailInstances = computed(() => detail.value?.instances || [])
const detailSteps = computed(() => Array.isArray(detail.value?.steps) ? detail.value.steps : [])
const detailHasRetry = computed(() => detailSteps.value.some((st) => Number(st.attempt) > 0))

async function loadDetail(id, silent = false) {
  if (!silent) detailLoading.value = true
  try {
    const full = await api.getProvisioning(id)
    if (detail.value?.provisioning_id === id) {
      detail.value = full
      detailError.value = ''
    }
  } catch (e) {
    if (detail.value?.provisioning_id === id && !silent) detailError.value = e.message
    if (silent) throw e
  } finally {
    if (!silent) detailLoading.value = false
  }
}

async function openDetail(row) {
  detail.value = row // the list row already has plan and instances: show it at once
  detailError.value = ''
  await loadDetail(row.provisioning_id)
}

function closeDetail() {
  detail.value = null
  detailError.value = ''
}

// --- actions ---------------------------------------------------------------

async function retry(row) {
  const ok = await ask({
    level: 'caution',
    title: '重试开通',
    message: `重新执行订单 ${row.order_id} 的开通？`,
    impact: ['会重新执行这一单。本机开通在这次请求里做完；集群代理开通在入队后就返回，结果随后出现在列表里。', '不会为同一订单创建第二份任务。'],
    confirmText: '重试',
  })
  if (!ok) return
  busy.value = row.provisioning_id
  try {
    await api.retryProvisioning(row.provisioning_id)
    toast.success('已重试')
  } catch (e) {
    // The Saga still writes the failed step and the job status before it
    // returns the error, so the open drawer has to be read again either way.
    toast.error(e)
  }
  await refreshAll()
  if (detail.value?.provisioning_id === row.provisioning_id) {
    await loadDetail(row.provisioning_id, true).catch(() => {})
  }
  busy.value = ''
}

async function release(row) {
  const ok = await ask({
    level: 'caution',
    title: '释放开通的资源',
    message: `释放订单 ${row.order_id} 开通的全部实例？`,
    impact: ['GPU 卡退回计算池。', '订单不退款。'],
    confirmText: '释放',
  })
  if (!ok) return
  busy.value = row.provisioning_id
  try {
    const out = await api.releaseProvisioning(row.provisioning_id)
    await refreshAll()
    const pending = (out?.instances || []).some((x) => x.status && x.status !== 'RELEASED')
    toast.success(pending ? '已提交释放，完成后列表会变成已释放' : '已释放本次开通的资源')
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

// Force release (platform only): the dialog shows what it will do and asks for
// the reason; the server decides whether the job may be released.
const force = ref(null)

function startForce(row) {
  force.value = { kind: 'job', id: row.provisioning_id }
}

async function forceDone(out) {
  force.value = null
  const n = (out?.released || []).length
  if (out?.no_op) toast.info('这个任务之前已经强制释放过了，没有再做任何改动')
  else toast.success(`已强制释放 ${n} 个实例；${out?.notified ? '已通知租户' : '未能通知租户'}。不自动退款，请通知财务走红字流程`)
  closeDetail()
  await refreshAll()
}

function toggleRow(row) {
  const id = row.provisioning_id
  if (selected.value.includes(id)) {
    selected.value = selected.value.filter((x) => x !== id)
    return
  }
  if (selected.value.length >= MAX_BATCH_RETRY) {
    toast.info(`一次最多重试 ${MAX_BATCH_RETRY} 个任务`)
    return
  }
  selected.value = [...selected.value, id]
}

function toggleAll() {
  if (allSelected.value) {
    selected.value = []
    return
  }
  const ids = retryableRows.value.map((r) => r.provisioning_id)
  selected.value = ids.slice(0, MAX_BATCH_RETRY)
  if (ids.length > MAX_BATCH_RETRY) toast.info(`一次最多重试 ${MAX_BATCH_RETRY} 个任务，已选前 ${MAX_BATCH_RETRY} 个`)
}

async function batchRetry() {
  const ids = [...selected.value]
  if (!ids.length) return
  if (ids.length > MAX_BATCH_RETRY) {
    toast.error(`一次最多重试 ${MAX_BATCH_RETRY} 个任务，请减少选择`)
    return
  }
  const ok = await ask({
    level: 'caution',
    title: '批量重试开通',
    message: `重试选中的 ${ids.length} 个失败任务？`,
    impact: [`每个任务都会重新执行。本机开通在这次请求里做完；集群代理开通在入队后就返回。最多同时 ${BATCH_RETRY_CONCURRENCY} 个。`, '失败的任务不会中断其余任务。'],
    confirmText: '开始重试',
  })
  if (!ok) return
  batching.value = true
  try {
    const results = await runLimited(ids, BATCH_RETRY_CONCURRENCY, (id) => api.retryProvisioning(id))
    const failed = results.filter((r) => !r.ok)
    if (!failed.length) {
      toast.success(`已重试 ${ids.length} 个任务`)
    } else {
      const first = failed[0].error
      toast.error(`${ids.length - failed.length} 个已重试，${failed.length} 个失败：${first?.message || '未知错误'}`)
    }
    selected.value = []
    await refreshAll()
  } finally {
    batching.value = false
  }
}

onMounted(async () => {
  document.addEventListener('visibilitychange', onPageVisibility)
  if (canPickTenant.value) {
    try {
      tenants.value = (await api.listTenants()).items || []
    } catch {
      tenants.value = []
    }
  }
  await refreshAll()
  connectEvents()
})
onUnmounted(() => {
  document.removeEventListener('visibilitychange', onPageVisibility)
  disconnectEvents()
})
</script>
