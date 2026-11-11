<template>
  <section class="hero-row">
    <article class="hero-card">
      <div class="stat-kicker">进行中</div>
      <div class="hero-money">{{ running }}</div>
      <p class="muted tiny">支付成功后自动开通。失败会回滚并留下原因。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">已开通</div>
      <div class="hero-money amt-available">{{ active }}</div>
      <p class="muted tiny">全部成功才交付。回滚失败会停在部分回滚，补偿完成前不能再开通。</p>
    </article>
    <article class="hero-card">
      <div class="stat-kicker">失败 / 已回滚</div>
      <div class="hero-money" :class="{ 'amt-frozen': failed }">{{ failed }}</div>
      <p class="muted tiny">看清原因后再重试，不会对同一订单新建第二份任务。</p>
    </article>
  </section>

  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div class="toolbar">
      <CsvExportButton filename="开通任务" :columns="exportColumns" :rows="items" />
    </div>
    <div v-if="!items.length" class="empty-board" style="padding:28px 8px;">
      <p class="lead">还没有开通任务。从商品广场下单并确认支付后会出现在这里。</p>
    </div>
    <article v-for="row in items" :key="row.provisioning_id" class="account-card job-card" style="margin-bottom:12px;">
      <header class="account-card-head">
        <div>
          <div class="account-name">订单 {{ row.order_id }}</div>
          <div class="muted tiny mono">{{ row.provisioning_id }} · 重试 {{ row.retry_count }} 次</div>
        </div>
        <span class="badge" :class="jobClass(row.status)">{{ jobLabel(row.status) }}</span>
      </header>
      <p v-if="row.rollback_reason" class="danger-text tiny">{{ row.rollback_reason }}</p>
      <div class="bind-graph" style="margin:8px 0;">
        <span v-for="inst in row.instances" :key="inst.instance_id" class="bind-node">
          {{ inst.sku_code }} · {{ inst.status }}
        </span>
      </div>
      <div class="muted tiny">{{ formatTime(row.started_at) }} → {{ formatTime(row.finished_at) || '进行中' }}</div>
      <div class="actions" style="justify-content:flex-start; margin-top:10px;">
        <Can cap="provisioning.retry">
          <button
            v-if="row.status === 'FAILED' || row.status === 'ROLLED_BACK' || row.status === 'PARTIAL'"
            class="btn btn-sm"
            type="button"
            :disabled="busy === row.provisioning_id"
            @click="retry(row)"
          >重试</button>
        </Can>
        <Can cap="provisioning.release">
          <button
            v-if="portal && row.status === 'ACTIVE' && hasRunning(row)"
            class="btn secondary btn-sm"
            type="button"
            :disabled="busy === row.provisioning_id"
            @click="release(row)"
          >释放资源</button>
        </Can>
        <router-link v-if="portal" class="usage-link" to="/resources">我的资源</router-link>
      </div>
    </article>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { session } from '../auth'
import { failWhen, usePolling } from '../composables/usePolling'
import Can from '../components/Can.vue'
import CsvExportButton from '../components/CsvExportButton.vue'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask } = useConfirm()
const toast = useToast()

const items = ref([])
const error = ref('')
const notice = ref('')
const busy = ref('')
const portal = computed(() => session.data_scope?.type === 'tenant')
const running = computed(() => items.value.filter((x) => x.status === 'PENDING' || x.status === 'PROVISIONING').length)
const active = computed(() => items.value.filter((x) => x.status === 'ACTIVE').length)
const failed = computed(() => items.value.filter((x) => x.status === 'FAILED' || x.status === 'ROLLED_BACK' || x.status === 'PARTIAL').length)

function jobLabel(s) {
  return { PENDING: '等待', PROVISIONING: '开通中', ACTIVE: '已开通', FAILED: '失败', ROLLED_BACK: '已回滚', PARTIAL: '部分回滚' }[s] || s
}
function jobClass(s) {
  if (s === 'ACTIVE') return 'on'
  if (s === 'FAILED' || s === 'ROLLED_BACK' || s === 'PARTIAL') return 'danger-badge'
  return 'warn'
}
const exportColumns = [
  { title: '开通任务', key: 'provisioning_id' },
  { title: '订单', key: 'order_id' },
  { title: '状态', get: (r) => jobLabel(r.status) },
  { title: '重试次数', key: 'retry_count' },
  { title: '失败原因', key: 'rollback_reason' },
  { title: '实例', get: (r) => (r.instances || []).map((i) => `${i.sku_code}:${i.status}`).join('; ') },
  { title: '开始', key: 'started_at' },
  { title: '结束', key: 'finished_at' },
]
function hasRunning(row) {
  return (row.instances || []).some((x) => x.status && x.status !== 'RELEASED')
}
function formatTime(iso) {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

async function reload() {
  error.value = ''
  try {
    const data = await api.listProvisioning()
    items.value = data.items || []
  } catch (e) {
    error.value = e.message
  }
}

async function retry(row) {
  busy.value = row.provisioning_id
  error.value = ''
  try {
    await api.retryProvisioning(row.provisioning_id)
    notice.value = '已重试'
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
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
  error.value = ''
  notice.value = ''
  try {
    await api.releaseProvisioning(row.provisioning_id)
    notice.value = '已释放本次开通的资源'
    await reload()
  } catch (e) {
    toast.error(e)
  } finally {
    busy.value = ''
  }
}

onMounted(reload)
usePolling(failWhen(reload, () => !!error.value), { interval: 8000 })
</script>
