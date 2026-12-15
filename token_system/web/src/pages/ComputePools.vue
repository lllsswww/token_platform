<template>
  <div class="toolbar">
    <div class="kind-switch" role="tablist" aria-label="计算资源">
      <button type="button" role="tab" :aria-selected="panel !== 'inventory'" :class="{ 'is-on': panel !== 'inventory' }" @click="panel = 'pools'">计算池</button>
      <button type="button" role="tab" :aria-selected="panel === 'inventory'" :class="{ 'is-on': panel === 'inventory' }" @click="panel = 'inventory'">库存</button>
    </div>
  </div>
  <Inventory v-if="panel === 'inventory'" />
  <template v-else>
  <section class="hero-row hero-4">
    <article class="hero-card">
      <div class="stat-kicker">GPU 余量</div>
      <div class="hero-money">{{ totalAvailable }}<span class="stat-den"> / {{ totalCapacity }}</span></div>
      <p class="muted tiny">已占用 {{ totalUsed }} 张。单价不在池上。</p>
    </article>
    <article class="hero-card" data-service-card>
      <div class="stat-kicker">算力服务在线</div>
      <div class="hero-money">
        <span class="dot" :class="nodeReady ? 'green' : 'red'"></span>
        {{ nodeReady ? '在线' : '离线' }}
      </div>
      <p class="muted tiny">表示算力进程可以访问，不代表 GPU 设备健康。网关不会直连 kube-apiserver。</p>
    </article>
    <article class="hero-card" data-gpu-health :data-state="health.state">
      <div class="stat-kicker">GPU 设备健康</div>
      <div class="hero-money">
        <span class="dot" :class="healthDot"></span>
        {{ healthTitle }}
      </div>
      <p v-if="invState === 'ok' && health.state !== 'none'" class="muted tiny" data-gpu-health-detail>
        空闲 {{ health.idle }} · 占用 {{ health.allocated }} · 异常 {{ health.unhealthy }} · 排空 {{ health.draining }}
        · 最近上报 {{ ageText(health.ageSec) }}<template v-if="health.staleNodes"> · {{ health.staleNodes }} 个节点的上报已过期</template>
        <button v-if="canSeeInventory" class="usage-link" type="button" @click="panel = 'inventory'">查看库存</button>
      </p>
      <p v-else-if="invState === 'ok'" class="muted tiny">还没有任何 GPU 上报。上报到达后，这里显示每张卡的状态。</p>
      <p v-else-if="invState === 'off'" class="muted tiny">没有配置库存上报，看不到设备状态。</p>
      <p v-else class="muted tiny">上报数据暂时读不到，稍后刷新重试。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">计算池</div>
      <div class="hero-money">{{ items.length }}</div>
      <p class="muted tiny">单集群接入。维护中的池不会再被 Allocate。</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>

    <div class="toolbar">
      <Can cap="compute.pool.write">
        <button class="btn" type="button" @click="startCreate">新建计算池</button>
      </Can>
      <router-link v-if="canSeeInstances" class="usage-link" to="/compute/instances">查看实例</router-link>
      <router-link v-if="canWriteChannel" class="usage-link" to="/channels">登记为渠道</router-link>
    </div>

    <DraftFormModal
      :track="record"
      :open="editing"
      :title="form.id ? '编辑计算池' : '新建计算池'"
      subtitle="绑定集群与 GPU 型号；有上报时容量由库存自动覆盖。"
      label="计算池"
      wide
      :dirty="recordDirty"
      :resumed="formResumed"
    >
    <form class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label for="pool-name">名称</label>
          <input id="pool-name" v-model="form.name" required placeholder="例如 a100-prod" data-pool-name />
        </div>
        <div>
          <label for="pool-status">状态</label>
          <select id="pool-status" v-model="form.status">
            <option value="active">可用</option>
            <option value="maintenance">维护</option>
          </select>
        </div>
        <div>
          <label for="pool-cluster">集群引用</label>
          <input
            id="pool-cluster"
            v-model="form.cluster_ref"
            required
            list="pool-clusters"
            placeholder="选择已上报的集群，或直接输入"
            autocomplete="off"
            data-pool-cluster
          />
          <datalist id="pool-clusters">
            <option v-for="c in clusters" :key="c" :value="c" />
          </datalist>
        </div>
        <div>
          <label for="pool-model">GPU 型号</label>
          <input
            id="pool-model"
            v-model="form.gpu_type"
            required
            list="pool-models"
            placeholder="选择已上报的型号，或直接输入"
            autocomplete="off"
            data-pool-model
          />
          <datalist id="pool-models">
            <option v-for="m in models" :key="m" :value="m" />
          </datalist>
        </div>
        <div>
          <label for="pool-capacity">卡数容量</label>
          <input
            id="pool-capacity"
            v-model.number="form.capacity"
            type="number"
            min="1"
            max="100000"
            placeholder="例如 8"
            :required="!capacityLocked"
            :disabled="capacityLocked"
            data-capacity
          />
          <p v-if="capacityLocked" class="muted tiny" data-capacity-note>由上报覆盖：这个集群和型号有 GPU 上报，容量会随每次上报更新为“空闲 + 占用”的卡数，手填不会保留。要看明细去「资源库存」。</p>
        </div>
        <div>
          <label for="pool-ttl">闲置回收 TTL（秒）</label>
          <input id="pool-ttl" v-model.number="form.idle_ttl_sec" type="number" min="0" max="2592000" required />
        </div>
      </div>
      <p v-if="hint.message" class="pool-hint warn" role="status" :data-hint-level="hint.level" data-pool-hint>{{ hint.message }}</p>
      <p class="muted tiny" style="margin-top:10px;">idle_ttl_sec=0 关闭闲置回收。大于 0 时，超时未活跃且未绑定客户订单的常驻实例会 Release 回池。不要在池上填价格。</p>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="record.askClose()">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>
    </DraftFormModal>

    <div v-if="!items.length && !editing" class="empty-board" style="padding: 28px 8px;">
      <p class="lead">还没有计算池。点「新建计算池」添加；集群和型号可以从已上报的数据里选。</p>
    </div>

    <div class="account-grid">
      <article v-for="item in items" :key="item.id" class="account-card" :data-pool-id="item.id">
        <header class="account-card-head">
          <div>
            <div class="account-name">{{ item.name }}</div>
            <div class="muted tiny mono">{{ item.cluster_ref }} · {{ item.gpu_type }}</div>
          </div>
          <div class="actions" style="gap:6px;">
            <span class="badge" :class="item.status === 'active' ? 'on' : 'warn'">{{ item.status === 'active' ? '可用' : '维护' }}</span>
            <span class="badge" :class="item.node_ready ? 'on' : 'off'">{{ item.node_ready ? '服务在线' : '服务离线' }}</span>
          </div>
        </header>
        <div class="money-pair">
          <div>
            <div class="stat-kicker">已用</div>
            <div class="stat-value"><span class="mono">{{ item.used }}</span></div>
          </div>
          <div>
            <div class="stat-kicker">剩余</div>
            <div class="stat-value"><span class="mono">{{ item.available }}</span><span class="stat-den">/ {{ item.capacity }}</span></div>
          </div>
        </div>
        <div class="meter" :class="meterClass(item)">
          <span :style="{ width: usedPct(item) + '%' }"></span>
        </div>
        <div class="muted tiny" style="margin-top:8px;">
          占用 {{ usedPct(item) }}% · 常驻副本，不是每请求抢卡 ·
          闲置回收 {{ item.idle_ttl_sec > 0 ? item.idle_ttl_sec + 's' : '关闭' }}
        </div>
        <div class="muted tiny" style="margin-top:4px;" data-capacity-source>
          容量来源：
          <span class="badge" :class="item.reported ? 'on' : 'off'">{{ item.reported ? '上报' : '手工' }}</span>
          <template v-if="item.reported">
            · 最近一次上报 {{ reportedAtText(item.reported_at) }}
            <button v-if="canSeeInventory" class="usage-link" type="button" @click="panel = 'inventory'">查看库存</button>
          </template>
        </div>
        <div v-if="refsKnown" class="muted tiny pool-refs" data-pool-refs>
          <template v-if="refsOf(item).total">
            <router-link
              class="usage-link"
              data-pool-refs-link
              :to="{ path: '/catalog', query: { pool: String(item.id), status: 'all' } }"
            >被 {{ refsOf(item).total }} 个商品引用</router-link>
            <span>（在售 {{ refsOf(item).onSale }}）</span>
          </template>
          <template v-else>没有商品引用这个池</template>
        </div>
        <div class="topup-row" v-if="canWrite">
          <button class="btn secondary btn-sm" type="button" @click="startEdit(item)">编辑</button>
        </div>
      </article>
    </div>
    <DraftDock :drafts="formDrafts" :hidden="formAnyOpen" @open="pageDraft.resume" @drop="pageDraft.drop" />
  </section>
  </template>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'
import Inventory from './Inventory.vue'
import DraftDock from '../components/DraftDock.vue'
import DraftFormModal from '../components/DraftFormModal.vue'
import { useDraftPage } from '../composables/formDraft'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'
import { ageText } from '../inventory-view'
import {
  clusterOptions, gpuHealth, modelCheck, modelOptions, poolChanges, poolImpact, refCounts,
} from '../pool-view'

const { ask } = useConfirm()
const toast = useToast()

const items = ref([])
const error = ref('')
const editing = ref(false)
const saving = ref(false)
const nodeReady = ref(false)
// what the inventory reports (GPU health, the cluster and model suggestions);
// null while unknown. invState: 'ok' | 'off' (not configured) | 'error'
const summary = ref(null)
const invState = ref('ok')
// SKUs that point at a pool; null when this account cannot list SKUs
const refs = ref(null)
const canWrite = computed(() => hasCap('compute.pool.write'))
const canSeeInstances = computed(() => hasCap('compute.instance.read'))
const canWriteChannel = computed(() => hasCap('channel.write'))
const canSeeInventory = computed(() => hasCap('compute.pool.read'))
const panel = ref('pools')
const form = reactive(emptyForm())
const pageDraft = useDraftPage('compute-pools')
const formDrafts = pageDraft.drafts
const formResumed = pageDraft.resumed
const formAnyOpen = pageDraft.anyOpen
const record = pageDraft.track({
  kind: 'pool',
  open: editing,
  slot: () => (form.id ? `pool:${form.id}` : 'pool:new'),
  payload: () => ({
    id: form.id,
    name: form.name,
    cluster_ref: form.cluster_ref,
    gpu_type: form.gpu_type,
    capacity: form.capacity,
    idle_ttl_sec: form.idle_ttl_sec,
    status: form.status,
    orig: form.orig ? { ...form.orig } : null,
  }),
  title: () => (form.id ? '编辑计算池' : '新建计算池'),
  hint: () => form.name || '',
  apply(payload) {
    Object.assign(form, emptyForm(), payload)
    if (form.id) {
      const item = items.value.find((i) => i.id === form.id)
      form.before = item ? { ...item } : null
    }
  },
})
const recordDirty = record.dirty

// A pool whose cluster and model have GPU reports gets its capacity rewritten by
// every report, so the field is read-only for it. Changing the cluster or model
// to something unreported makes the field editable again.
const sameKey = (a, b) => String(a || '').trim().toLowerCase() === String(b || '').trim().toLowerCase()
const capacityLocked = computed(() =>
  !!form.orig && sameKey(form.orig.cluster_ref, form.cluster_ref) && sameKey(form.orig.gpu_type, form.gpu_type))

const clusters = computed(() => clusterOptions(summary.value, items.value))
const models = computed(() => modelOptions(summary.value, items.value, form.cluster_ref))
const hint = computed(() => modelCheck({ cluster: form.cluster_ref, model: form.gpu_type }, summary.value))

const health = computed(() => gpuHealth(summary.value))
const healthDot = computed(() => ({ ok: 'green', bad: 'red', warn: 'gray', none: 'gray' }[health.value.state]))
const healthTitle = computed(() => {
  if (invState.value !== 'ok') return '未知'
  const h = health.value
  if (h.state === 'none') return '暂无上报'
  if (h.state === 'bad') return `${h.unhealthy} 张异常`
  if (h.state === 'warn') return '需关注'
  return '正常'
})

const refsKnown = computed(() => refs.value !== null)
const noRefs = { total: 0, onSale: 0 }
function refsOf(item) {
  return refs.value?.get(item.id) || noRefs
}

function reportedAtText(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString()
}

const totalUsed = computed(() => items.value.reduce((n, it) => n + (it.used || 0), 0))
const totalCapacity = computed(() => items.value.reduce((n, it) => n + (it.capacity || 0), 0))
const totalAvailable = computed(() => Math.max(0, totalCapacity.value - totalUsed.value))

// Nothing is pre-filled: the old defaults (local, sim-A100, 4) were development
// values that ended up in a production form.
function emptyForm() {
  return { id: null, name: '', cluster_ref: '', gpu_type: '', capacity: '', idle_ttl_sec: 0, status: 'active', orig: null, before: null }
}

function usedPct(item) {
  if (!item.capacity) return 0
  return Math.min(100, Math.round((item.used / item.capacity) * 100))
}

function meterClass(item) {
  const p = usedPct(item)
  if (p >= 90) return 'danger'
  if (p >= 70) return 'warn'
  return ''
}

// The pool list is the page. The inventory (GPU health, suggestions) and the
// SKU list (reference counts) are extras: when they cannot be read the page
// still works and says so where the extra would have been.
async function load() {
  error.value = ''
  const [pools, inventory, skus] = await Promise.allSettled([
    api.listComputePools(),
    api.getInventorySummary(),
    hasCap('sku.read') ? api.listSKUs() : Promise.resolve(null),
  ])
  if (pools.status === 'rejected') throw pools.reason
  items.value = pools.value.items || []
  nodeReady.value = !!pools.value.node_ready

  if (inventory.status === 'fulfilled') {
    summary.value = inventory.value
    invState.value = 'ok'
  } else {
    summary.value = null
    invState.value = inventory.reason?.code === 'INVENTORY_NOT_CONFIGURED' ? 'off' : 'error'
  }
  refs.value = skus.status === 'fulfilled' && skus.value ? refCounts(skus.value.items || []) : null
}

function startCreate() {
  record.openFresh(() => {
    Object.assign(form, emptyForm())
  })
}

function startEdit(item) {
  record.openFresh(() => {
    Object.assign(form, {
      id: item.id,
      name: item.name,
      cluster_ref: item.cluster_ref,
      gpu_type: item.gpu_type,
      capacity: item.capacity,
      idle_ttl_sec: item.idle_ttl_sec ?? 0,
      status: item.status,
      orig: item.reported ? { cluster_ref: item.cluster_ref, gpu_type: item.gpu_type } : null,
      before: { ...item },
    })
  })
}

function bodyOf() {
  return {
    name: form.name,
    cluster_ref: form.cluster_ref,
    gpu_type: form.gpu_type,
    capacity: Number(form.capacity) || 0,
    idle_ttl_sec: Math.max(0, Number(form.idle_ttl_sec) || 0),
    status: form.status,
  }
}

// Changing an existing pool is confirmed with what changes (and what it means);
// a pool nobody changed is not sent at all.
async function confirmChange(body) {
  const changes = poolChanges(form.before, body)
  if (!changes.length) {
    toast.info('没有改动。')
    editing.value = false
    return false
  }
  return ask({
    level: 'caution',
    title: '修改计算池',
    message: `确认修改「${form.before.name}」？`,
    impact: poolImpact(form.before, body, changes),
    confirmText: '确认修改',
  })
}

async function save() {
  const body = bodyOf()
  const wasEdit = !!form.id
  const warning = hint.value.level === 'warn' ? hint.value.message : ''
  if (wasEdit && !(await confirmChange(body))) return
  saving.value = true
  try {
    if (wasEdit) await api.updateComputePool(form.id, body)
    else await api.createComputePool(body)
    record.settle()
    editing.value = false
    toast.success(warning ? `已保存。注意：${warning}` : '已保存')
    try {
      await load()
    } catch (e) {
      error.value = e.message
    }
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
