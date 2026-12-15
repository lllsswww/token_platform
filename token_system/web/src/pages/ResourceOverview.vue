<template>
  <section class="card">
    <DataTable
      v-bind="list.bind"
      :columns="columns"
      row-key="instance_id"
      search-placeholder="实例号 / 订单号 / 任务号"
      empty-text="没有符合条件的资源。"
      @page="list.goPage"
      @search="list.search"
      @retry="list.reload"
    >
      <template #toolbar>
        <form class="ro-filters" data-ro-filters @submit.prevent="list.refilter()">
          <label class="inline-filter">
            状态
            <select v-model="list.filters.group" data-ro-status @change="list.refilter()">
              <option v-for="g in STATUS_GROUPS" :key="g.key" :value="g.key">{{ g.label }}</option>
            </select>
          </label>
          <label class="inline-filter">
            类型
            <select v-model="list.filters.resource_type" data-ro-type @change="list.refilter()">
              <option value="">全部</option>
              <option v-for="t in RESOURCE_TYPES" :key="t.key" :value="t.key">{{ t.label }}</option>
            </select>
          </label>
          <label v-if="canPickTenant" class="inline-filter">
            租户
            <TenantSelect v-model="list.filters.tenant_id" :tenants="tenants" clearable empty-label="全部租户" placeholder="全部租户" />
          </label>
          <label class="inline-filter">
            <input v-model="list.filters.sku_code" type="text" placeholder="商品编码" data-ro-sku aria-label="商品编码" />
          </label>
          <label class="inline-filter">
            <input v-model="list.filters.cluster" type="text" placeholder="集群" data-ro-cluster aria-label="集群" />
          </label>
          <button class="btn btn-sm" type="submit" :disabled="list.loading" data-ro-apply>筛选</button>
          <button class="btn secondary btn-sm" type="button" :disabled="list.loading" data-ro-reset @click="resetFilters">重置</button>
          <button v-if="embedded" class="usage-link" type="button" @click="emit('show-jobs')">开通任务</button>
          <router-link v-else class="usage-link" to="/provisioning">开通任务</router-link>
        </form>
      </template>

      <template #cell-instance_id="{ row }">
        <div class="mono" data-ro-id>{{ row.instance_id }}</div>
        <div class="muted tiny">{{ row.sku_name || row.sku_code }}</div>
      </template>
      <template #cell-resource_type="{ row }">{{ resourceTypeLabel(row.resource_type) }}</template>
      <template #cell-tenant_id="{ row }">{{ tenantName(row.tenant_id) }}</template>
      <template #cell-status="{ row }">
        <span class="badge" :class="instanceStatusClass(row.status)" data-ro-badge>{{ instanceStatusLabel(row.status) }}</span>
      </template>
      <template #cell-cluster_ref="{ row }"><span class="mono">{{ row.cluster_ref || '—' }}</span></template>
      <template #cell-provisioning_id="{ row }"><span class="mono tiny">{{ row.provisioning_id }}</span></template>
      <template #cell-created_at="{ row }"><span class="muted tiny">{{ formatTime(row.created_at) }}</span></template>
      <template #cell-actions="{ row }">
        <div class="actions" data-ro-actions>
          <button class="btn secondary btn-sm" type="button" data-ro-open @click="openDetail(row)">详情</button>
          <Can cap="provisioning.retry">
            <button v-if="canOfferRetry(row)" class="btn btn-sm" type="button" data-ro-retry :disabled="busy === row.instance_id" @click="retry(row)">重试</button>
          </Can>
          <Can cap="resource.force_release">
            <button v-if="canOfferForceRelease(row)" class="btn danger btn-sm" type="button" data-ro-force :disabled="busy === row.instance_id" @click="startForce('instance', row.instance_id)">强制释放</button>
          </Can>
        </div>
      </template>
    </DataTable>
  </section>

  <FormModal
    :open="!!detail"
    title="资源详情"
    label="资源详情"
    wide
    :guard="false"
    data-ro-drawer
    @close="closeDetail"
  >
      <p v-if="detailError" class="alert err" role="alert" data-ro-detail-error>{{ detailError }}</p>
      <p v-if="detailLoading" class="muted tiny">正在读取详情…</p>
      <div class="prov-detail-top">
        <span class="badge" :class="instanceStatusClass(detail.status)">{{ instanceStatusLabel(detail.status) }}</span>
        <span class="mono tiny" data-ro-detail-id>{{ detail.instance_id }}</span>
      </div>
      <dl class="prov-dl">
        <dt>对象编号</dt><dd class="mono" data-ro-target>{{ detail.instance_id }}</dd>
        <dt>商品</dt><dd>{{ detail.sku_name || detail.sku_code }} <span class="muted tiny mono">{{ detail.sku_code }}</span></dd>
        <dt>类型</dt><dd>{{ resourceTypeLabel(detail.resource_type) }}</dd>
        <dt>租户</dt><dd>{{ tenantName(detail.tenant_id) }}</dd>
        <dt>集群</dt><dd class="mono">{{ detail.cluster_ref || '—' }}</dd>
        <dt>创建时间</dt><dd>{{ formatFullTime(detail.created_at) || '—' }}</dd>
        <dt>释放时间</dt><dd>{{ formatFullTime(detail.released_at) || '—' }}</dd>
      </dl>

      <h3 class="prov-h">绑定关系</h3>
      <p v-if="!(detail.bindings || []).length" class="muted tiny" data-ro-no-bindings>没有绑定。</p>
      <table v-else class="price-table" data-ro-bindings>
        <thead><tr><th>类型</th><th>对象</th><th>状态</th></tr></thead>
        <tbody>
          <tr v-for="b in detail.bindings" :key="b.id">
            <td>{{ b.bind_type }}</td>
            <td class="mono">{{ b.instance_id === detail.instance_id ? b.bind_instance_id : b.instance_id }}</td>
            <td>{{ b.status }}</td>
          </tr>
        </tbody>
      </table>

      <h3 class="prov-h">开通任务与订单</h3>
      <p v-if="!job && !detailLoading" class="muted tiny">没有读到开通任务。</p>
      <dl v-if="job" class="prov-dl" data-ro-job>
        <dt>任务号</dt><dd class="mono">{{ job.provisioning_id }}</dd>
        <dt>订单号</dt><dd class="mono" data-ro-order>{{ job.order_id }}</dd>
        <dt>任务状态</dt><dd><span class="badge" :class="jobClass(job.status)">{{ jobLabel(job.status) }}</span></dd>
        <template v-if="job.cluster_ref"><dt>集群</dt><dd class="mono" data-ro-cluster>{{ job.cluster_ref }}</dd></template>
        <dt>重试次数</dt><dd>{{ job.retry_count }}</dd>
        <dt>结束时间</dt><dd>{{ formatFullTime(job.finished_at) || '—' }}</dd>
      </dl>
      <p v-if="job?.rollback_reason" class="alert err" data-ro-reason>{{ job.rollback_reason }}</p>

      <h3 class="prov-h">计量样本</h3>
      <p v-if="samplesError" class="alert err" role="alert" data-ro-samples-error>{{ samplesError }}</p>
      <p v-else-if="samplesLoading" class="muted tiny">正在读取计量样本…</p>
      <p v-else-if="!detailError && !samples.length" class="muted tiny" data-ro-samples-empty>还没有计量样本。</p>
      <table v-else-if="samples.length" class="price-table" data-ro-samples>
        <thead><tr><th>时间</th><th>用量</th><th>费用来源</th></tr></thead>
        <tbody>
          <tr v-for="row in samples" :key="row.request_id">
            <td>
              <div>{{ formatFullTime(row.at) }}</div>
              <div v-if="row.sample_from" class="muted tiny">{{ formatFullTime(row.sample_from) }} – {{ formatFullTime(row.sample_to) }}</div>
            </td>
            <td class="mono" data-ro-sample-usage>{{ sampleUsageText(row) }}</td>
            <td data-ro-sample-source>{{ sampleSourceText(row) }}</td>
          </tr>
        </tbody>
      </table>
      <p v-if="samples.length && samplesTotal > samples.length" class="muted tiny" data-ro-samples-more>
        最近 {{ samples.length }} 条，共 {{ samplesTotal }} 条。
        <button class="btn secondary btn-sm" type="button" data-ro-samples-more-btn :disabled="samplesMore" @click="moreSamples">更早的样本</button>
      </p>

      <div class="actions prov-detail-actions">
        <Can cap="provisioning.retry">
          <button v-if="canOfferRetry(detail)" class="btn btn-sm" type="button" data-ro-detail-retry :disabled="busy === detail.instance_id" @click="retry(detail)">重试</button>
        </Can>
        <Can cap="resource.force_release">
          <button v-if="canOfferForceRelease(detail)" class="btn danger btn-sm" type="button" data-ro-detail-force @click="startForce('instance', detail.instance_id)">强制释放</button>
        </Can>
      </div>
    <template #footer>
      <button class="btn secondary btn-sm" type="button" data-ro-close @click="closeDetail">关闭</button>
    </template>
  </FormModal>

  <ForceReleaseDialog v-if="force" :target="force" @close="force = null" @done="forceDone" />
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'
import FormModal from '../components/FormModal.vue'
import DataTable from '../components/DataTable.vue'
import ForceReleaseDialog from '../components/ForceReleaseDialog.vue'
import TenantSelect from '../components/TenantSelect.vue'
import { usePagedList } from '../composables/usePagedList'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'
import {
  OVERVIEW_PAGE_SIZE, RESOURCE_TYPES, STATUS_GROUPS, buildOverviewQuery, canOfferForceRelease, canOfferRetry,
  emptyOverviewFilters, instanceStatusClass, instanceStatusLabel, isOverviewFiltered,
} from '../force-release'
import { formatFullTime, formatTime, jobClass, jobLabel, resourceTypeLabel } from '../provisioning-view'

defineProps({
  embedded: { type: Boolean, default: false },
})
const emit = defineEmits(['show-jobs'])

const { ask } = useConfirm()
const toast = useToast()

const tenants = ref([])
const canPickTenant = computed(() => hasCap('tenant.read'))

const list = usePagedList((params) => api.listResources(buildOverviewQuery(params, params.page, params.page_size)), {
  pageSize: OVERVIEW_PAGE_SIZE,
  filters: emptyOverviewFilters(),
  isFiltered: isOverviewFiltered,
})

// the tenant box has no submit of its own: picking one reloads from page 1
watch(() => list.filters.tenant_id, () => list.refilter())

const columns = [
  { key: 'instance_id', title: '实例' },
  { key: 'resource_type', title: '类型' },
  { key: 'tenant_id', title: '租户' },
  { key: 'status', title: '状态' },
  { key: 'cluster_ref', title: '集群' },
  { key: 'provisioning_id', title: '开通任务' },
  { key: 'created_at', title: '创建时间' },
  { key: 'actions', title: '' },
]

function tenantName(id) {
  const t = tenants.value.find((x) => Number(x.id) === Number(id))
  return t?.name || `#${id}`
}

function resetFilters() {
  return list.reset()
}

const busy = ref('')
const force = ref(null)

// --- detail drawer ---------------------------------------------------------

const detail = ref(null)
const job = ref(null)
const detailLoading = ref(false)
const detailError = ref('')
const samples = ref([])
const samplesTotal = ref(0)
const samplesPage = ref(1)
const samplesLoading = ref(false)
const samplesMore = ref(false)
const samplesError = ref('')

function sampleUsageText(row) {
  const n = row?.usage ?? ''
  const unit = { gpu_second: 'GPU·秒', token: 'tokens', quantity: '用量' }[row?.usage_unit] || ''
  return unit ? `${n} ${unit}` : String(n)
}

function sampleSourceText(row) {
  const ref = row?.cost_source_ref || ''
  if (row?.cost_source === 'sku') return ref ? `商品价 · ${ref}` : '商品价'
  if (row?.cost_source === 'model') return ref ? `模型价 · ${ref}` : '模型价'
  return ref || '未标注'
}

async function loadSamples(id, page = 1) {
  if (page <= 1) {
    samplesLoading.value = true
    samplesError.value = ''
    samples.value = []
    samplesTotal.value = 0
    samplesPage.value = 1
  } else {
    samplesMore.value = true
  }
  try {
    const out = await api.listResourceSamples(id, `page=${page}&page_size=20`)
    if (detail.value?.instance_id !== id) return
    const items = out?.items || []
    samples.value = page <= 1 ? items : samples.value.concat(items)
    samplesTotal.value = Number(out?.total) || 0
    samplesPage.value = page
  } catch (e) {
    if (detail.value?.instance_id !== id) return
    if (page <= 1) samplesError.value = e?.message || '计量样本读取失败'
    else toast.error(e)
  } finally {
    if (detail.value?.instance_id === id) {
      samplesLoading.value = false
      samplesMore.value = false
    }
  }
}

function moreSamples() {
  const id = detail.value?.instance_id
  if (!id || samplesMore.value) return
  return loadSamples(id, samplesPage.value + 1)
}

async function openDetail(row) {
  detail.value = row
  job.value = null
  detailError.value = ''
  samples.value = []
  samplesTotal.value = 0
  samplesPage.value = 1
  samplesError.value = ''
  samplesMore.value = false
  samplesLoading.value = true
  detailLoading.value = true
  const id = row.instance_id
  try {
    const full = await api.getResource(id)
    if (detail.value?.instance_id !== id) return
    detail.value = full
    const pending = [loadSamples(id)]
    if (full.provisioning_id) {
      pending.push(api.getProvisioning(full.provisioning_id).then((j) => {
        if (detail.value?.instance_id === id) job.value = j
      }))
    }
    await Promise.all(pending)
  } catch (e) {
    if (detail.value?.instance_id === id) {
      detailError.value = e.message
      samplesLoading.value = false
    }
  } finally {
    if (detail.value?.instance_id === id) detailLoading.value = false
  }
}

function closeDetail() {
  detail.value = null
  job.value = null
  detailError.value = ''
  samples.value = []
  samplesTotal.value = 0
  samplesPage.value = 1
  samplesError.value = ''
  samplesMore.value = false
  samplesLoading.value = false
}

// --- actions ---------------------------------------------------------------

async function retry(row) {
  const ok = await ask({
    level: 'caution',
    title: '重试开通',
    message: `重新执行开通任务 ${row.provisioning_id}？`,
    impact: ['会重新执行这一单。本机开通在这次请求里做完；集群代理开通在入队后就返回，结果随后出现在列表里。', '重试后仍然失败的，可以再强制释放。'],
    confirmText: '重试',
  })
  if (!ok) return
  busy.value = row.instance_id
  try {
    await api.retryProvisioning(row.provisioning_id)
    toast.success('已重试')
    closeDetail()
    await list.reload()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

function startForce(kind, id) {
  force.value = { kind, id }
}

async function forceDone(out) {
  force.value = null
  const n = (out?.released || []).length
  if (out?.no_op) toast.info('这个任务之前已经强制释放过了，没有再做任何改动')
  else toast.success(`已强制释放 ${n} 个实例；${out?.notified ? '已通知租户' : '未能通知租户'}。不自动退款，请通知财务走红字流程`)
  closeDetail()
  await list.reload()
}

onMounted(async () => {
  if (canPickTenant.value) {
    try {
      tenants.value = (await api.listTenants()).items || []
    } catch {
      tenants.value = []
    }
  }
  await list.load()
})
</script>
