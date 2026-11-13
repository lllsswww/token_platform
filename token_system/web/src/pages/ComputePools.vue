<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">GPU 余量</div>
      <div class="hero-money">{{ totalAvailable }}<span class="stat-den"> / {{ totalCapacity }}</span></div>
      <p class="muted tiny">已占用 {{ totalUsed }} 张。单价不在池上。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">节点</div>
      <div class="hero-money">
        <span class="dot" :class="nodeReady ? 'green' : 'red'"></span>
        {{ nodeReady ? 'Ready' : '未就绪' }}
      </div>
      <p class="muted tiny">Ready 表示算力进程在线。网关不会直连 kube-apiserver。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">计算池</div>
      <div class="hero-money">{{ items.length }}</div>
      <p class="muted tiny">单集群接入。维护中的池不会再被 Allocate。</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="toolbar">
      <Can cap="compute.pool.write">
        <button class="btn" type="button" @click="startCreate">新建计算池</button>
      </Can>
      <router-link v-if="canSeeInstances" class="usage-link" to="/compute/instances">查看实例</router-link>
      <router-link v-if="canWriteChannel" class="usage-link" to="/channels">登记为渠道</router-link>
    </div>

    <form v-if="editing" class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>名称</label>
          <input v-model="form.name" required placeholder="local-gpu" />
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="active">可用</option>
            <option value="maintenance">维护</option>
          </select>
        </div>
        <div>
          <label>集群引用</label>
          <input v-model="form.cluster_ref" required placeholder="local 或 k8s://gpu-a" />
        </div>
        <div>
          <label>GPU 型号</label>
          <input v-model="form.gpu_type" required placeholder="sim-A100" />
        </div>
        <div>
          <label for="pool-capacity">卡数容量</label>
          <input
            id="pool-capacity"
            v-model.number="form.capacity"
            type="number"
            min="1"
            max="100000"
            :required="!capacityLocked"
            :disabled="capacityLocked"
            data-capacity
          />
          <p v-if="capacityLocked" class="muted tiny" data-capacity-note>由上报覆盖：这个集群和型号有 GPU 上报，容量会随每次上报更新为“空闲 + 占用”的卡数，手填不会保留。要看明细去「资源库存」。</p>
        </div>
        <div>
          <label>闲置回收 TTL（秒）</label>
          <input v-model.number="form.idle_ttl_sec" type="number" min="0" max="2592000" required />
        </div>
      </div>
      <p class="muted tiny" style="margin-top:10px;">idle_ttl_sec=0 关闭闲置回收。大于 0 时，超时未活跃且未绑定客户订单的常驻实例会 Release 回池。不要在池上填价格。</p>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>

    <div v-if="!items.length && !editing" class="empty-board" style="padding: 28px 8px;">
      <p class="lead">还没有计算池。启动控制面后会预置 local-gpu；也可以手动新建。</p>
    </div>

    <div class="account-grid">
      <article v-for="item in items" :key="item.id" class="account-card">
        <header class="account-card-head">
          <div>
            <div class="account-name">{{ item.name }}</div>
            <div class="muted tiny mono">{{ item.cluster_ref }} · {{ item.gpu_type }}</div>
          </div>
          <div class="actions" style="gap:6px;">
            <span class="badge" :class="item.status === 'active' ? 'on' : 'warn'">{{ item.status === 'active' ? '可用' : '维护' }}</span>
            <span class="badge" :class="item.node_ready ? 'on' : 'off'">{{ item.node_ready ? 'Ready' : '未就绪' }}</span>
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
            <router-link v-if="canSeeInventory" class="usage-link" to="/compute/inventory">查看库存</router-link>
          </template>
        </div>
        <div class="topup-row" v-if="canWrite">
          <button class="btn secondary btn-sm" type="button" @click="startEdit(item)">编辑</button>
        </div>
      </article>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'

const items = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const nodeReady = ref(false)
const canWrite = computed(() => hasCap('compute.pool.write'))
const canSeeInstances = computed(() => hasCap('compute.instance.read'))
const canWriteChannel = computed(() => hasCap('channel.write'))
const canSeeInventory = computed(() => hasCap('compute.pool.read'))
const form = reactive(emptyForm())

// A pool whose cluster and model have GPU reports gets its capacity rewritten by
// every report, so the field is read-only for it. Changing the cluster or model
// to something unreported makes the field editable again.
const sameKey = (a, b) => String(a || '').trim().toLowerCase() === String(b || '').trim().toLowerCase()
const capacityLocked = computed(() =>
  !!form.orig && sameKey(form.orig.cluster_ref, form.cluster_ref) && sameKey(form.orig.gpu_type, form.gpu_type))

function reportedAtText(iso) {
  if (!iso) return '—'
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? iso : d.toLocaleString()
}

const totalUsed = computed(() => items.value.reduce((n, it) => n + (it.used || 0), 0))
const totalCapacity = computed(() => items.value.reduce((n, it) => n + (it.capacity || 0), 0))
const totalAvailable = computed(() => Math.max(0, totalCapacity.value - totalUsed.value))

function emptyForm() {
  return { id: null, name: '', cluster_ref: 'local', gpu_type: 'sim-A100', capacity: 4, idle_ttl_sec: 0, status: 'active', orig: null }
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

async function load() {
  error.value = ''
  const data = await api.listComputePools()
  items.value = data.items || []
  nodeReady.value = !!data.node_ready
}

function startCreate() {
  notice.value = ''
  Object.assign(form, emptyForm())
  editing.value = true
}

function startEdit(item) {
  notice.value = ''
  Object.assign(form, {
    id: item.id,
    name: item.name,
    cluster_ref: item.cluster_ref,
    gpu_type: item.gpu_type,
    capacity: item.capacity,
    idle_ttl_sec: item.idle_ttl_sec ?? 0,
    status: item.status,
    orig: item.reported ? { cluster_ref: item.cluster_ref, gpu_type: item.gpu_type } : null,
  })
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const body = {
      name: form.name,
      cluster_ref: form.cluster_ref,
      gpu_type: form.gpu_type,
      capacity: Number(form.capacity) || 0,
      idle_ttl_sec: Math.max(0, Number(form.idle_ttl_sec) || 0),
      status: form.status,
    }
    if (form.id) await api.updateComputePool(form.id, body)
    else await api.createComputePool(body)
    editing.value = false
    notice.value = '已保存'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
