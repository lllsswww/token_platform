<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">GPU 可售</div>
      <div class="hero-money">{{ gpu.sellable }}<span class="stat-den"> / {{ gpu.total }}</span></div>
      <p class="muted tiny">空闲 {{ gpu.idle }} · 占用 {{ gpu.allocated }} · 不健康 {{ gpu.unhealthy }} · 排空 {{ gpu.draining }}。整卡出售，过期的节点不计入可售。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">存储可售</div>
      <div class="hero-money" data-storage-sellable>{{ gbText(storageSellable) }}</div>
      <p class="muted tiny">各目标「物理空闲 − 已预占 − {{ summary.watermark_pct }}% 水位线」之和，不含过期和不可达的目标。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">上报新鲜度</div>
      <div class="hero-money" :class="{ 'inv-stale': staleTotal > 0 }" data-stale-total>{{ staleTotal > 0 ? `${staleTotal} 项已过期` : '全部新鲜' }}</div>
      <p class="muted tiny">超过 {{ summary.max_age_sec }} 秒没有新上报就算过期，过期的数据不参与分配，也不等于售罄。</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err" role="alert">{{ error }}</div>

    <div class="toolbar">
      <div class="kind-switch wrap" role="tablist" aria-label="资源类型">
        <button
          v-for="t in tabs"
          :key="t.value"
          type="button"
          role="tab"
          :aria-selected="tab === t.value"
          :class="{ 'is-on': tab === t.value }"
          :data-tab="t.value"
          @click="tab = t.value"
        >
          {{ t.label }} {{ t.count }}<span v-if="t.stale" class="inv-stale"> · {{ t.stale }} 过期</span>
        </button>
      </div>
      <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="reload">刷新</button>
      <Can cap="compute.pool.write">
        <button class="btn btn-sm" type="button" data-open-report @click="toggleReport">{{ reporting ? '收起手工上报' : '手工上报' }}</button>
      </Can>
      <router-link v-if="canSeePools" class="usage-link" to="/compute/pools">计算池</router-link>
    </div>

    <p v-if="loading" class="muted">正在读取库存…</p>

    <template v-else>
      <!-- GPU -->
      <div v-if="tab === 'gpu'" data-panel="gpu">
        <p v-if="!clusters.length" class="muted">还没有 GPU 上报。采集器或模拟器推送后会出现在这里，也可以用「手工上报」。</p>
        <div v-for="c in clusters" :key="c.cluster_ref" class="table-wrap inv-block">
          <h3 class="inv-title">
            <span class="mono">{{ c.cluster_ref }}</span>
            <span class="muted tiny"> 空闲 {{ c.idle }} · 占用 {{ c.allocated }} · 不健康 {{ c.unhealthy }} · 排空 {{ c.draining }} · 可售 {{ c.sellable }}</span>
          </h3>
          <table>
            <thead>
              <tr>
                <th>节点</th>
                <th>型号</th>
                <th class="num">显存</th>
                <th class="num">合计</th>
                <th class="num">空闲</th>
                <th class="num">占用</th>
                <th class="num">不健康</th>
                <th class="num">排空</th>
                <th class="num">可售</th>
                <th>上报</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              <template v-for="n in c.nodes" :key="nodeKey(n)">
                <tr :class="{ 'inv-row-stale': !n.fresh }" data-gpu-row>
                  <td class="mono">{{ n.node_name || '—' }}</td>
                  <td>{{ n.model }}</td>
                  <td class="num">{{ n.memory_gb }} GB</td>
                  <td class="num">{{ n.total }}</td>
                  <td class="num">{{ n.idle }}</td>
                  <td class="num">{{ n.allocated }}</td>
                  <td class="num">{{ n.unhealthy }}</td>
                  <td class="num">{{ n.draining }}</td>
                  <td class="num mono" data-sellable>{{ n.sellable }}</td>
                  <td>
                    <div class="tiny" :class="{ 'inv-stale': !n.fresh }" data-age>{{ ageText(n.age_sec) }}</div>
                    <span class="badge" :class="gpuState(n).tone" data-state>{{ gpuState(n).label }}</span>
                  </td>
                  <td><button class="btn secondary btn-sm" type="button" data-devices @click="toggleDevices(n)">{{ opened === nodeKey(n) ? '收起' : '设备' }}</button></td>
                </tr>
                <tr v-if="opened === nodeKey(n)" data-device-row>
                  <td colspan="11">
                    <p v-if="devicesLoading" class="muted tiny">正在读取设备…</p>
                    <p v-else-if="!devicesOf(n).length" class="muted tiny">没有设备明细。</p>
                    <table v-else class="inv-devices">
                      <thead>
                        <tr><th>设备 UUID</th><th>状态</th><th>MIG</th><th>最近上报</th></tr>
                      </thead>
                      <tbody>
                        <tr v-for="d in devicesOf(n)" :key="d.device_uuid">
                          <td class="mono tiny">{{ d.device_uuid }}</td>
                          <td>{{ d.status }}</td>
                          <td class="tiny">{{ d.mig_profile || '—' }}</td>
                          <td class="tiny">{{ formatTime(d.observed_at) }}</td>
                        </tr>
                      </tbody>
                    </table>
                  </td>
                </tr>
              </template>
            </tbody>
          </table>
        </div>
      </div>

      <!-- storage -->
      <div v-else-if="tab === 'storage'" class="table-wrap" data-panel="storage">
        <table>
          <thead>
            <tr>
              <th>集群</th>
              <th>类型 / 协议</th>
              <th>fabric / 网络</th>
              <th class="num">总量</th>
              <th class="num">物理空闲</th>
              <th class="num">已预占</th>
              <th class="num">水位线</th>
              <th class="num">可售量</th>
              <th class="num">吞吐</th>
              <th>上报</th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="!summary.storage.length">
              <td colspan="10" class="muted">还没有存储上报。</td>
            </tr>
            <tr v-for="r in summary.storage" :key="r.id" :class="{ 'inv-row-stale': r.state !== 'ok' }" data-storage-row>
              <td class="mono">{{ r.cluster_ref }}</td>
              <td>
                <div>{{ r.storage_class }} / {{ r.protocol }}</div>
                <div v-if="r.endpoint" class="muted tiny mono">{{ r.endpoint }}</div>
              </td>
              <td class="tiny">{{ [r.fabric, r.network_id].filter(Boolean).join(' / ') || '—' }}</td>
              <td class="num">{{ gbText(r.capacity_total_gb) }}</td>
              <td class="num">{{ gbText(r.capacity_free_gb) }}</td>
              <td class="num">{{ gbText(r.reserved_gb) }}</td>
              <td class="num">{{ gbText(r.watermark_gb) }}</td>
              <td class="num mono" data-sellable>{{ gbText(r.sellable_gb) }}</td>
              <td class="num">{{ mbpsText(r.throughput_mbps) }}</td>
              <td>
                <div class="tiny" :class="{ 'inv-stale': !r.fresh }" data-age>{{ ageText(r.age_sec) }}</div>
                <span class="badge" :class="stateInfo(r.state).tone" data-state>{{ stateInfo(r.state).label }}</span>
              </td>
            </tr>
          </tbody>
        </table>
        <p class="muted tiny">CSI / 挂载健康还没有采集，这里的「不可达」只反映采集器能否连上存储。</p>
      </div>

      <!-- network -->
      <div v-else class="table-wrap" data-panel="network">
        <table>
          <thead>
            <tr>
              <th>集群</th>
              <th>fabric / 网络 ID</th>
              <th class="num">带宽</th>
              <th class="num">已预占</th>
              <th class="num">水位线</th>
              <th class="num">可售</th>
              <th>上报</th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="!summary.network.length">
              <td colspan="7" class="muted">还没有网络上报。</td>
            </tr>
            <tr v-for="r in summary.network" :key="r.id" :class="{ 'inv-row-stale': r.state !== 'ok' }" data-network-row>
              <td class="mono">{{ r.cluster_ref }}</td>
              <td>{{ [r.fabric, r.network_id].filter(Boolean).join(' / ') || '—' }}</td>
              <td class="num">{{ mbpsText(r.bandwidth_mbps) }}</td>
              <td class="num">{{ mbpsText(r.reserved_mbps) }}</td>
              <td class="num">{{ mbpsText(r.watermark_mbps) }}</td>
              <td class="num mono" data-sellable>{{ mbpsText(r.sellable_mbps) }}</td>
              <td>
                <div class="tiny" :class="{ 'inv-stale': !r.fresh }" data-age>{{ ageText(r.age_sec) }}</div>
                <span class="badge" :class="stateInfo(r.state).tone" data-state>{{ stateInfo(r.state).label }}</span>
              </td>
            </tr>
          </tbody>
        </table>
        <p class="muted tiny">端口健康和吞吐摘要还没有采集（需要 UFM 遥测），这里的「不健康」只来自上报里的 healthy 标记。</p>
      </div>
    </template>
  </section>

  <section v-if="reporting" class="card" data-report-panel>
    <h3 class="inv-title">手工上报</h3>
    <p class="muted tiny">用于联调。每一类都是对该集群的<strong>整体快照</strong>：没有出现在列表里的目标会被标为不可达或不健康；不勾选的类别保持原样。数据只在 1 分钟内算新鲜，之后需要重新上报。</p>
    <button v-if="!reportOpen" class="btn" type="button" @click="reportOpen = true">继续上报</button>
    <DraftFormModal
      :track="record"
      :open="reportOpen"
      title="手工上报"
      subtitle="每一类都是对该集群的整体快照。数据只在 1 分钟内算新鲜。"
      label="手工上报"
      wide
      :dirty="recordDirty"
      :resumed="formResumed"
    >
    <div v-if="formError" class="alert err" role="alert" data-form-error>{{ formError }}</div>
    <div class="kind-switch" role="tablist" aria-label="上报方式">
      <button type="button" role="tab" :class="{ 'is-on': mode === 'form' }" data-mode="form" @click="setMode('form')">表单</button>
      <button type="button" role="tab" :class="{ 'is-on': mode === 'json' }" data-mode="json" @click="setMode('json')">JSON</button>
    </div>
    <form class="inset-form" @submit.prevent="submitReport">
      <template v-if="mode === 'form'">
        <div class="grid2">
          <div>
            <label for="inv-cluster">集群引用</label>
            <input id="inv-cluster" v-model="form.cluster_ref" placeholder="local 或 k8s://gpu-a" autocomplete="off" />
          </div>
        </div>

        <fieldset class="inv-field">
          <legend><label><input v-model="form.withGPU" type="checkbox" data-with="gpu" /> 上报 GPU</label></legend>
          <div v-if="form.withGPU" class="grid2">
            <div><label>节点名</label><input v-model="form.gpu.node" placeholder="node-01" /></div>
            <div><label>型号</label><input v-model="form.gpu.model" placeholder="A100" /></div>
            <div><label>显存（GB）</label><input v-model.number="form.gpu.memory_gb" type="number" min="0" /></div>
            <div><label>空闲卡数</label><input v-model.number="form.gpu.idle" type="number" min="0" data-gpu-idle /></div>
            <div><label>占用卡数</label><input v-model.number="form.gpu.allocated" type="number" min="0" /></div>
            <div><label>不健康卡数</label><input v-model.number="form.gpu.unhealthy" type="number" min="0" /></div>
            <div><label>排空卡数</label><input v-model.number="form.gpu.draining" type="number" min="0" /></div>
          </div>
          <p v-if="form.withGPU" class="muted tiny">表单每次只描述一个节点上的一种型号；多个节点请用 JSON。设备 UUID 由节点和序号生成，重复上报指的是同一批卡。</p>
        </fieldset>

        <fieldset class="inv-field">
          <legend><label><input v-model="form.withStorage" type="checkbox" data-with="storage" /> 上报存储</label></legend>
          <div v-if="form.withStorage" class="grid2">
            <div><label>存储类型</label><input v-model="form.storage.storage_class" placeholder="vast" /></div>
            <div><label>协议</label><input v-model="form.storage.protocol" placeholder="nfs" /></div>
            <div><label>fabric（可空）</label><input v-model="form.storage.fabric" placeholder="ib" /></div>
            <div><label>网络 ID（可空）</label><input v-model="form.storage.network_id" /></div>
            <div><label>访问端点</label><input v-model="form.storage.endpoint" placeholder="10.0.0.1" /></div>
            <div><label>总量（GB）</label><input v-model.number="form.storage.capacity_total_gb" type="number" min="0" data-storage-total /></div>
            <div><label>空闲（GB）</label><input v-model.number="form.storage.capacity_free_gb" type="number" min="0" data-storage-free /></div>
            <div><label>吞吐（Mbps）</label><input v-model.number="form.storage.throughput_mbps" type="number" min="0" /></div>
            <div><label>副本数</label><input v-model.number="form.storage.replication" type="number" min="1" /></div>
            <div class="inv-checks">
              <label><input v-model="form.storage.encrypted" type="checkbox" /> 已加密</label>
              <label><input v-model="form.storage.reachable" type="checkbox" /> 可达</label>
            </div>
          </div>
        </fieldset>

        <fieldset class="inv-field">
          <legend><label><input v-model="form.withNetwork" type="checkbox" data-with="network" /> 上报网络</label></legend>
          <div v-if="form.withNetwork" class="grid2">
            <div><label>fabric</label><input v-model="form.network.fabric" placeholder="ib" /></div>
            <div><label>网络 ID（PKey）</label><input v-model="form.network.network_id" /></div>
            <div><label>带宽（Mbps）</label><input v-model.number="form.network.bandwidth_mbps" type="number" min="0" /></div>
            <div class="inv-checks"><label><input v-model="form.network.healthy" type="checkbox" /> 健康</label></div>
          </div>
        </fieldset>
      </template>

      <template v-else>
        <label for="inv-json">上报 JSON</label>
        <textarea id="inv-json" v-model="jsonText" rows="14" spellcheck="false" class="mono" data-json></textarea>
        <p class="muted tiny">字段：<span class="mono">cluster_ref</span>、<span class="mono">storage[]</span>、<span class="mono">network[]</span>、<span class="mono">gpus[]</span>（每张卡必须有 <span class="mono">device_uuid</span>）。某类不写或写 null 表示不上报；写空数组 <span class="mono">[]</span> 会把该集群这一类全部标为不可用。</p>
      </template>

      <div class="actions inv-actions">
        <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
        <button class="btn" type="submit" :disabled="submitting" data-submit-report>提交上报</button>
      </div>
    </form>
    </DraftFormModal>
    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
</template>

<script setup>
import { computed, nextTick, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import { usePolling } from '../composables/usePolling'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'
import { describeError } from '../error-codes'
import { isInputProblem } from '../form-error'
import {
  ageText, buildReport, emptyReportForm, gbText, gpuState, groupGPUByCluster, hasEmptyClass,
  mbpsText, parseReportJSON, reportImpact, staleCount, stateInfo,
} from '../inventory-view'

// Resource inventory (console). The numbers come from GET
// /compute/inventory/summary, which applies the same formulas as allocation:
// free − holds − watermark, and only for observations younger than max_age_sec.
const toast = useToast()
const { ask } = useConfirm()

const summary = ref(emptySummary())
const loading = ref(true)
const error = ref('')
const tab = ref('gpu')

const canSeePools = computed(() => hasCap('compute.pool.read'))
const gpu = computed(() => summary.value.gpu)
const clusters = computed(() => groupGPUByCluster(summary.value.gpu.groups))
const storageSellable = computed(() => summary.value.storage.reduce((n, r) => n + (r.sellable_gb || 0), 0))
const gpuStale = computed(() => staleCount(summary.value.gpu.groups))
const storageStale = computed(() => staleCount(summary.value.storage))
const networkStale = computed(() => staleCount(summary.value.network))
const staleTotal = computed(() => gpuStale.value + storageStale.value + networkStale.value)
const tabs = computed(() => [
  { value: 'gpu', label: 'GPU', count: summary.value.gpu.groups.length, stale: gpuStale.value },
  { value: 'storage', label: '存储', count: summary.value.storage.length, stale: storageStale.value },
  { value: 'network', label: '网络', count: summary.value.network.length, stale: networkStale.value },
])

function emptySummary() {
  return {
    max_age_sec: 60,
    watermark_pct: 10,
    storage: [],
    network: [],
    gpu: { total: 0, idle: 0, allocated: 0, unhealthy: 0, draining: 0, sellable: 0, groups: [] },
  }
}

function normalize(data) {
  const base = emptySummary()
  return {
    ...base,
    ...data,
    storage: data?.storage || [],
    network: data?.network || [],
    gpu: { ...base.gpu, ...(data?.gpu || {}), groups: data?.gpu?.groups || [] },
  }
}

async function refresh() {
  try {
    summary.value = normalize(await api.getInventorySummary())
    error.value = ''
    if (opened.value) await loadDevices()
  } catch (e) {
    if (e?.cancelled) return
    error.value = describeError(e, '读取库存失败').message || e.message
    throw e
  }
}

async function reload() {
  loading.value = true
  try {
    await refresh()
  } catch {
    // shown in the banner
  } finally {
    loading.value = false
  }
}

// refresh throws on failure, so the poller backs off while the server is down
usePolling(refresh, { interval: 8000 })

onMounted(async () => {
  try {
    await refresh()
  } catch {
    // shown in the banner
  } finally {
    loading.value = false
  }
})

// ---- GPU device detail ----
const opened = ref('')
const devices = ref([])
const devicesLoading = ref(false)

function nodeKey(n) {
  return `${n.cluster_ref}|${n.node_name}|${n.model}`
}

async function loadDevices() {
  try {
    const raw = await api.getInventory()
    devices.value = raw?.gpus || []
  } catch (e) {
    if (!e?.cancelled) toast.error(e)
  }
}

async function toggleDevices(n) {
  const key = nodeKey(n)
  if (opened.value === key) {
    opened.value = ''
    return
  }
  opened.value = key
  devicesLoading.value = true
  try {
    await loadDevices()
  } finally {
    devicesLoading.value = false
  }
}

function devicesOf(n) {
  return devices.value
    .filter((d) => d.cluster_ref === n.cluster_ref && (d.node_name || '') === (n.node_name || '') && d.model === n.model)
    .sort((a, b) => String(a.device_uuid).localeCompare(String(b.device_uuid)))
}

function formatTime(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString()
}

// ---- manual report ----
const reporting = ref(false)
const reportOpen = ref(true)
const mode = ref('form')
const form = reactive(emptyReportForm())
const jsonText = ref('')
const pageDraft = useDraftPage('inventory')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'report',
  open: reportOpen,
  isOpen: () => reporting.value && reportOpen.value,
  slot: () => 'report:new',
  payload: () => ({
    mode: mode.value,
    jsonText: jsonText.value,
    form: JSON.parse(JSON.stringify(form)),
  }),
  title: () => '手工上报',
  hint: () => form.cluster_ref || '',
  apply(payload) {
    reporting.value = true
    mode.value = payload.mode || 'form'
    jsonText.value = payload.jsonText || ''
    Object.assign(form, emptyReportForm(), payload.form || {})
  },
  afterClose() {
    reporting.value = false
  },
})
const recordDirty = record.dirty
const formError = ref('')
const submitting = ref(false)

const TEMPLATE = {
  cluster_ref: 'local',
  gpus: [
    { device_uuid: 'GPU-manual-1', node_name: 'node-01', model: 'A100', memory_gb: 80, status: 'idle' },
  ],
}

function toggleReport() {
  formError.value = ''
  if (reporting.value) {
    record.askClose()
    return
  }
  reportOpen.value = true
  reporting.value = true
  nextTick(() => record.present(false))
}

function setMode(next) {
  if (next === mode.value) return
  formError.value = ''
  if (next === 'json') {
    // carry over what the form already says; fall back to a template
    let seed = TEMPLATE
    try {
      seed = buildReport(form)
    } catch {
      seed = TEMPLATE
    }
    jsonText.value = JSON.stringify(seed, null, 2)
  }
  mode.value = next
}

async function submitReport() {
  formError.value = ''
  let report
  try {
    report = mode.value === 'form' ? buildReport(form) : parseReportJSON(jsonText.value)
  } catch (e) {
    if (isInputProblem(e)) {
      formError.value = e.message
      return
    }
    throw e
  }
  const risky = hasEmptyClass(report)
  const ok = await ask({
    level: risky ? 'danger' : 'caution',
    title: '确认手工上报',
    message: `向集群 ${report.cluster_ref} 上报库存。`,
    impact: reportImpact(report),
    expect: risky ? report.cluster_ref : '',
    confirmText: '上报',
  })
  if (!ok) return
  submitting.value = true
  try {
    await api.postInventory(report)
    toast.success(`已上报集群 ${report.cluster_ref}`)
    record.settle()
    reportOpen.value = false
    reporting.value = false
    await reload()
  } catch (e) {
    toast.error(e)
  } finally {
    submitting.value = false
  }
}
</script>
