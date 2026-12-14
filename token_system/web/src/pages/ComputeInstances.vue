<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <DataTable
      :columns="columns"
      v-bind="list.bind"
      row-key="instance_id"
      search-placeholder="搜索实例、模型或计算池"
      empty-text="还没有实例。启动推理进程会为 INFERENCE_MODELS 自动 Allocate，或在这里手动发布。"
      @page="list.goPage"
      @sort="list.sortBy"
      @search="list.search"
      @retry="list.reload"
    >
      <template #toolbar>
        <Can cap="compute.instance.write">
          <button class="btn" type="button" @click="startCreate">发布常驻副本</button>
          <button class="btn secondary" type="button" :disabled="sampling" @click="sampleNow">立即上报时长</button>
        </Can>
        <label class="inline-filter">
          状态
          <select v-model="list.filters.status" data-filter-status @change="list.refilter()">
            <option value="">全部</option>
            <option value="running">running</option>
            <option value="creating">creating</option>
            <option value="failed">failed</option>
            <option value="released">released</option>
          </select>
        </label>
      </template>

      <template #above>
        <DraftFormModal
          :track="record"
          :open="editing"
          title="发布常驻副本"
          subtitle="为模型在计算池上 Allocate 常驻 GPU 实例。"
          label="实例"
          :dirty="recordDirty"
          :resumed="formResumed"
        >
        <form class="inset-form" @submit.prevent="allocate">
          <div class="grid2">
            <div>
              <label>模型名</label>
              <input v-model="form.model" required placeholder="demo-gpu" class="mono" />
            </div>
            <div>
              <label>计算池</label>
              <SearchSelect
                v-model="form.pool_id"
                :options="poolOptions"
                placeholder="自动选择可用池"
                search-placeholder="搜索计算池"
                clearable
                empty-label="自动选择可用池"
              />
            </div>
            <div>
              <label>占用卡数</label>
              <input v-model.number="form.gpu_count" type="number" min="1" max="64" />
            </div>
          </div>
          <p class="muted tiny" style="margin-top:10px;">同一模型在同一池里重复发布会复用已 running 的实例。</p>
          <div class="actions" style="margin-top: 14px;">
            <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
            <button class="btn" type="submit" :disabled="saving">Allocate</button>
          </div>
        </form>
        </DraftFormModal>
      </template>

      <template #cell-instance="{ row: item }">
        <div class="mono">{{ shortId(item.instance_id) }}</div>
        <div class="muted tiny">{{ item.gpu_type || '—' }}</div>
      </template>
      <template #cell-model="{ row: item }"><span class="mono">{{ item.model }}</span></template>
      <template #cell-pool="{ row: item }">{{ item.pool_name || ('#' + item.pool_id) }}</template>
      <template #cell-gpu_count="{ row: item }"><span class="mono">{{ item.gpu_count }}</span></template>
      <template #cell-status="{ row: item }">
        <span class="badge" :class="statusClass(item.status)">{{ statusLabel(item.status) }}</span>
      </template>
      <template #cell-started="{ row: item }">
        <div>{{ formatTime(item.started_at) }}</div>
        <div v-if="item.released_at" class="muted tiny">释放 {{ formatTime(item.released_at) }}</div>
      </template>
      <template #cell-actions="{ row: item }">
        <button
          v-if="item.status === 'running' || item.status === 'creating' || item.status === 'failed'"
          class="btn link"
          type="button"
          @click="release(item)"
        >
          释放
        </button>
      </template>
    </DataTable>
    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'
import SearchSelect from '../components/SearchSelect.vue'
import DataTable from '../components/DataTable.vue'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import { usePagedList } from '../composables/usePagedList'
import { namedOptions } from '../select-options'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask } = useConfirm()
const toast = useToast()

// server-paged; status is a server filter, q searches instance, model and pool name
const list = usePagedList((params) => api.listComputeInstances(params), {
  filters: { status: '' },
  isFiltered: (f) => f.status !== '',
})
const pools = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const sampling = ref(false)
const canWrite = computed(() => hasCap('compute.instance.write'))
const columns = computed(() => [
  { key: 'instance', title: '实例', sortable: true, sortKey: 'instance_id' },
  { key: 'model', title: '模型', sortable: true },
  { key: 'pool', title: '计算池', sortable: true },
  { key: 'gpu_count', title: '卡数', sortable: true, align: 'num' },
  { key: 'status', title: '状态', sortable: true },
  { key: 'started', title: '开始', sortable: true, sortKey: 'created_at' },
  ...(canWrite.value ? [{ key: 'actions', title: '操作' }] : []),
])
const poolOptions = computed(() => namedOptions(pools.value, (p) => `${p.name} · 余 ${p.available}/${p.capacity}`))
const form = reactive({ model: 'demo-gpu', pool_id: '', gpu_count: 1 })
const pageDraft = useDraftPage('compute-instances')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'instance',
  open: editing,
  slot: () => 'instance:new',
  payload: () => ({
    model: form.model,
    pool_id: form.pool_id,
    gpu_count: form.gpu_count,
  }),
  title: () => '发布常驻副本',
  hint: () => form.model || '',
  apply(payload) {
    form.model = payload.model ?? 'demo-gpu'
    form.pool_id = payload.pool_id ?? ''
    form.gpu_count = payload.gpu_count ?? 1
  },
})
const recordDirty = record.dirty

function statusLabel(s) {
  return ({ creating: '创建中', running: '运行中', failed: '失败', released: '已释放' })[s] || s
}

function statusClass(s) {
  if (s === 'running') return 'on'
  if (s === 'creating') return 'warn'
  if (s === 'failed') return 'danger-badge'
  return 'off'
}

function shortId(id) {
  if (!id) return '—'
  return id.length > 18 ? `${id.slice(0, 14)}…` : id
}

function formatTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

async function loadPools() {
  if (!hasCap('compute.pool.read')) return
  try {
    const data = await api.listComputePools()
    pools.value = data.items || []
  } catch {
    pools.value = []
  }
}

function startCreate() {
  record.openFresh(() => {
    notice.value = ''
    form.model = 'demo-gpu'
    form.pool_id = ''
    form.gpu_count = 1
  })
}

async function allocate() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const body = {
      model: form.model.trim(),
      gpu_count: Number(form.gpu_count) || 1,
    }
    if (form.pool_id) body.pool_id = Number(form.pool_id)
    await api.allocateCompute(body)
    record.settle()
    editing.value = false
    notice.value = '已保持 running'
    await list.reload()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function release(item) {
  const ok = await ask({
    level: 'caution',
    title: '释放实例',
    message: `释放实例 ${item.instance_id}？`,
    impact: ['卡会退回计算池。'],
    confirmText: '释放',
  })
  if (!ok) return
  error.value = ''
  notice.value = ''
  try {
    await api.releaseCompute(item.instance_id)
    notice.value = '已释放'
    await list.reload()
  } catch (e) {
    toast.error(e)
  }
}

async function sampleNow() {
  sampling.value = true
  error.value = ''
  notice.value = ''
  try {
    await api.sampleCompute()
    notice.value = '已上报本周期 GPU 时长，可到用量页查看 compute_usage'
  } catch (e) {
    error.value = e.message
  } finally {
    sampling.value = false
  }
}

onMounted(() => {
  list.load()
  loadPools()
})
</script>
