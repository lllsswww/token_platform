<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div class="toolbar">
      <label class="inline-filter">
        类型
        <select v-model="typeFilter" @change="reload">
          <option value="">全部</option>
          <option value="token">Token</option>
          <option value="compute">GPU</option>
          <option value="storage">存储</option>
          <option value="network">网络</option>
        </select>
      </label>
      <label class="inline-filter">
        状态
        <select v-model="statusFilter" @change="reload">
          <option value="RUNNING">运行中</option>
          <option value="">全部</option>
          <option value="RELEASED">已释放</option>
          <option value="FAILED">失败</option>
        </select>
      </label>
      <router-link class="usage-link" to="/provisioning">开通任务</router-link>
      <CsvExportButton filename="资源" :columns="exportColumns" :rows="items" :fetch-page="fetchExportPage" async-kind="resource" :export-filters="exportFilters" />
    </div>
    <div v-if="!items.length" class="empty-board" style="padding:28px 8px;">
      <p class="lead">{{ statusFilter === 'RUNNING' ? '没有运行中的资源。已释放的实例在状态下拉里选「已释放」或「全部」。' : '还没有资源。先到商品广场下单 GPU 或 Token 能力，支付后会自动出现在这里。' }}</p>
    </div>
    <div class="sku-grid">
      <article v-for="item in items" :key="item.instance_id" class="sku-card" :class="{ off: item.status === 'RELEASED' }">
        <header class="sku-card-head">
          <div>
            <div class="sku-type">{{ typeLabel(item.resource_type) }}</div>
            <div class="account-name">{{ item.sku_name || item.sku_code }}</div>
            <div class="muted tiny mono">{{ item.instance_id }}</div>
          </div>
          <span class="badge" :class="statusClass(item.status)">{{ statusLabel(item.status) }}</span>
        </header>
        <div v-if="item.bindings?.length" class="bind-graph">
          <span class="muted tiny">绑定</span>
          <span v-for="b in item.bindings" :key="b.id" class="bind-node">{{ b.bind_type }} → {{ shortId(b.bind_instance_id) }}</span>
        </div>
        <p class="muted tiny">开通 {{ item.provisioning_id }}</p>
        <p v-if="item.status === 'RELEASED'" class="muted tiny">已释放。这里没有删除按钮，回到商品广场即可删除对应商品。</p>
        <div class="actions" style="margin-top:auto; justify-content:flex-start;">
          <Can cap="order.write">
            <router-link
              v-if="item.status === 'RUNNING' && item.resource_type !== 'token'"
              class="btn link"
              :to="{ path: '/catalog', query: { bind_to: item.instance_id } }"
            >
              追加购买
            </router-link>
          </Can>
          <Can cap="provisioning.release">
            <button
              v-if="item.status !== 'RELEASED'"
              class="btn link"
              type="button"
              :disabled="busy === item.instance_id"
              @click="release(item)"
            >释放</button>
          </Can>
        </div>
      </article>
    </div>
  </section>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { api } from '../api'
import Can from '../components/Can.vue'
import CsvExportButton from '../components/CsvExportButton.vue'
import { dateTimeText } from '../export-range'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask } = useConfirm()
const toast = useToast()

const items = ref([])
const error = ref('')
const notice = ref('')
const busy = ref('')
const typeFilter = ref('')
const statusFilter = ref('RUNNING')

function shortId(id) {
  if (!id) return ''
  return id.length > 14 ? id.slice(0, 12) + '…' : id
}
function typeLabel(t) {
  return { token: 'Token', compute: 'GPU', storage: '存储', network: '网络' }[t] || t
}
function statusLabel(s) {
  return { CREATING: '开通中', RUNNING: '运行中', RELEASED: '已释放', FAILED: '失败' }[s] || s
}
function statusClass(s) {
  if (s === 'RUNNING') return 'on'
  if (s === 'FAILED') return 'danger-badge'
  return 'warn'
}

const exportColumns = [
  { title: '实例', key: 'instance_id' },
  { title: '类型', get: (r) => typeLabel(r.resource_type) },
  { title: '商品', get: (r) => r.sku_name || r.sku_code },
  { title: '商品编码', key: 'sku_code' },
  { title: '状态', get: (r) => statusLabel(r.status) },
  { title: '开通任务', key: 'provisioning_id' },
  { title: '绑定', get: (r) => (r.bindings || []).map((b) => `${b.bind_type}→${b.bind_instance_id}`).join('; ') },
  { title: '创建时间', get: (r) => dateTimeText(r.created_at) },
]

function resourceQuery() {
  const q = new URLSearchParams()
  if (typeFilter.value) q.set('resource_type', typeFilter.value)
  if (statusFilter.value) q.set('status', statusFilter.value)
  return q
}

// Full export of the type and status on screen, plus the panel's dates.
function exportFilters(win) {
  const query = {}
  if (typeFilter.value) query.resource_type = typeFilter.value
  if (statusFilter.value) query.status = statusFilter.value
  if (win.from) query.from = win.from
  if (win.to) query.to = win.to
  return query
}

// One page of the CSV export: the type and status filters of the page, the
// chosen dates, and explicit paging (the page itself loads without `page`).
function fetchExportPage({ page, pageSize, from, to }) {
  const q = resourceQuery()
  q.set('page', String(page))
  q.set('page_size', String(pageSize))
  if (from) q.set('from', from)
  if (to) q.set('to', to)
  return api.listResources(q.toString())
}

async function reload() {
  error.value = ''
  try {
    const data = await api.listResources(resourceQuery().toString())
    items.value = data.items || []
  } catch (e) {
    error.value = e.message
  }
}

async function release(item) {
  const ok = await ask({
    level: 'caution',
    title: '释放资源',
    message: `释放「${item.sku_name || item.sku_code}」？`,
    impact: ['同一开通任务里绑定的 GPU / 存储 / 网络会一起停用。', '卡退回计算池。', '订单不退款。'],
    confirmText: '释放',
  })
  if (!ok) return
  busy.value = item.instance_id
  error.value = ''
  notice.value = ''
  try {
    const out = await api.releaseResource(item.instance_id)
    notice.value = out?.status && out.status !== 'RELEASED'
      ? '已提交释放，完成后状态会变成已释放。同一开通任务里的资源会一起停用。'
      : '已释放。同一次开通的绑定资源一并停用。'
    await reload()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

onMounted(reload)
</script>
