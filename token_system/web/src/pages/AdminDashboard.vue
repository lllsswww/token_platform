<template>
  <div class="dash">
    <header class="dash-head">
      <div>
        <p class="dash-kicker">管理控制台</p>
        <h1>{{ hello() }}，{{ session.user?.name || '运营' }}</h1>
        <p class="lead">看平台是否健康、接入是否可用、有没有要处理的账和告警。范围：{{ scope }}。</p>
      </div>
      <div class="dash-head-side">
        <span class="muted tiny">更新于 {{ updated || '—' }}</span>
        <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="load">刷新</button>
      </div>
    </header>

    <div v-if="quick.length" class="dash-actions">
      <router-link v-for="item in quick" :key="item.path" :to="item.path">{{ item.name }}</router-link>
    </div>

    <p v-if="!settled" class="muted tiny dash-wait">正在汇总…</p>
    <p v-if="misses.length" class="alert err">部分数据没有加载：{{ misses.join('、') }}</p>

    <section v-if="kpis.length" class="dash-kpis" aria-label="运营指标">
      <article v-for="k in kpis" :key="k.label" class="kpi" :class="k.tone">
        <div class="stat-kicker">{{ k.label }}</div>
        <div class="kpi-value">{{ k.value }}<span v-if="k.unit" class="stat-den">{{ k.unit }}</span></div>
        <p class="stat-sub">{{ k.hint }}</p>
      </article>
    </section>

    <div class="dash-grid">
      <section v-if="canUsage" class="dash-panel" :class="canChannel ? 'span-8' : 'span-12'">
        <header class="dash-panel-head">
          <h2>近 7 日调用</h2>
          <span class="muted tiny">{{ usageCapped ? '柱状图 · 最近返回的请求' : '柱状图 · 成功请求数' }}</span>
        </header>
        <p v-if="!seen.usage" class="muted tiny">{{ settled ? '用量没有加载。' : '正在汇总…' }}</p>
        <template v-else>
          <BarChart :series="dailyRequests" aria="近七日成功请求柱状图" />
          <div class="stack-row">
            <span>样本 Token</span>
            <div class="stack" role="img" :aria-label="`输入 ${promptTokens}，输出 ${completionTokens}`">
              <span class="stack-a" :style="{ flex: promptTokens }"></span>
              <span class="stack-b" :style="{ flex: completionTokens }"></span>
            </div>
            <span class="muted tiny">输入 {{ intFmt(promptTokens) }} · 输出 {{ intFmt(completionTokens) }}</span>
          </div>
          <p class="muted tiny">{{ usageNote }}用量没有金额，费用看账单。</p>
        </template>
      </section>

      <section v-if="canChannel" class="dash-panel" :class="canUsage ? 'span-4' : 'span-6'">
        <header class="dash-panel-head">
          <h2>渠道状态</h2>
          <span class="muted tiny">环形图</span>
        </header>
        <p v-if="!seen.channels" class="muted tiny">{{ settled ? '渠道没有加载。' : '正在汇总…' }}</p>
        <DonutChart v-else :slices="channelSlices" center="渠道" aria="渠道状态分布" />
        <router-link v-if="hasCap('channel.health.read')" class="usage-link" to="/routing">打开路由观察</router-link>
      </section>

      <section v-if="canUsage" class="dash-panel span-6">
        <header class="dash-panel-head">
          <h2>模型用量</h2>
          <span class="muted tiny">条形图 · Token</span>
        </header>
        <p v-if="!seen.usage" class="muted tiny">{{ settled ? '用量没有加载。' : '正在汇总…' }}</p>
        <HBarList v-else :items="modelBars" aria="模型 Token 条形图" />
      </section>

      <section v-if="canUsage" class="dash-panel span-6">
        <header class="dash-panel-head">
          <h2>租户用量</h2>
          <span class="muted tiny">条形图 · Token</span>
        </header>
        <p v-if="!seen.usage" class="muted tiny">{{ settled ? '用量没有加载。' : '正在汇总…' }}</p>
        <HBarList v-else :items="tenantBars" aria="租户 Token 条形图" />
      </section>

      <section class="dash-panel" :class="canAudit ? 'span-5' : 'span-12'">
        <header class="dash-panel-head">
          <h2>运行与待办</h2>
          <router-link v-if="canAlert" class="usage-link" to="/alerts">告警</router-link>
        </header>
        <div v-if="health" class="dep-row">
          <span class="dep-pill" :class="depClass(health.mysql_ok)">MySQL {{ health.mysql_ok ? '正常' : '失败' }}</span>
          <span class="dep-pill" :class="depClass(health.redis_ok)">Redis {{ health.redis_ok ? '正常' : '失败' }}</span>
          <span class="dep-pill" :class="kafkaClass">Kafka {{ kafkaLabel }}</span>
        </div>
        <div v-if="gpuCapacity" class="gpu-block">
          <div class="hbar-meta">
            <span>GPU 占用</span>
            <span class="mono">{{ gpuUsed }} / {{ gpuCapacity }}</span>
          </div>
          <div class="meter" :class="gpuMeter">
            <span :style="{ width: gpuPct + '%' }"></span>
          </div>
        </div>
        <ul class="todo-list">
          <li v-for="item in todos" :key="item.text" :class="item.tone">
            <router-link v-if="item.to" :to="item.to">{{ item.text }}</router-link>
            <span v-else>{{ item.text }}</span>
          </li>
          <li v-if="!settled" class="muted">正在汇总…</li>
          <li v-else-if="!todos.length" class="muted">没有需要立刻处理的账、开通或告警。</li>
        </ul>
        <ul v-if="alerts.length" class="feed">
          <li v-for="a in alerts.slice(0, 4)" :key="a.id">
            <span class="badge" :class="a.severity === 'red' ? 'danger-badge' : 'warn'">{{ a.severity === 'red' ? '红' : '黄' }}</span>
            <span>{{ a.title }}</span>
          </li>
        </ul>
      </section>

      <section v-if="canAudit" class="dash-panel span-7">
        <header class="dash-panel-head">
          <h2>最近变更</h2>
          <router-link class="usage-link" to="/audit">审计</router-link>
        </header>
        <p v-if="!seen.audit" class="muted tiny">{{ settled ? '审计没有加载。' : '正在汇总…' }}</p>
        <ul v-else-if="audit.length" class="feed">
          <li v-for="row in audit" :key="row.id || row.created_at + row.action">
            <span class="muted tiny">{{ shortTime(row.created_at) }}</span>
            <span>{{ row.actor_name || row.actor_user_id || '系统' }}</span>
            <span class="mono">{{ row.action }}</span>
          </li>
        </ul>
        <p v-else class="muted tiny">还没有审计记录。</p>
      </section>
    </div>

    <DashCatalog />
  </div>
</template>

<script setup>
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { api } from '../api'
import { session, hasCap, scopeLabel } from '../auth'
import { failWhen, usePolling } from '../composables/usePolling'
import BarChart from '../components/BarChart.vue'
import HBarList from '../components/HBarList.vue'
import DonutChart from '../components/DonutChart.vue'
import DashCatalog from '../components/DashCatalog.vue'
import {
  hello, clock, shortTime, intFmt, fillDays, topGroups, usageQuery, monthUsageQuery,
  channelBucket, channelColors, collectStatus, isReceivable, payableStatuses, receivableAmount,
} from '../dashboard-util'

const health = ref(null)
const alerts = ref([])
const tenants = ref([])
const channels = ref([])
const usage = ref([])
const usageTotal = ref(0)
const monthRequests = ref(null)
const audit = ref([])
const payableItems = ref([])
const payableTotal = ref(0)
const payableComplete = ref(true)
const openOrderTotal = ref(0)
const failedTaskTotal = ref(0)
const pools = ref([])
const misses = ref([])
const updated = ref('')
const loading = ref(false)
const settled = ref(false)
const seen = reactive({
  health: false,
  alerts: false,
  tenants: false,
  channels: false,
  usage: false,
  month: false,
  audit: false,
  bills: false,
  orders: false,
  tasks: false,
  pools: false,
})
let alive = true

const canUsage = computed(() => hasCap('usage.read'))
const canChannel = computed(() => hasCap('channel.read'))
const canAlert = computed(() => hasCap('alert.read'))
const canAudit = computed(() => hasCap('audit.read'))
const scope = computed(() => scopeLabel())

const quick = computed(() => [
  { path: '/health', name: '健康', caps: ['health.read'] },
  { path: '/alerts', name: '告警', caps: ['alert.read'] },
  { path: '/traces', name: '请求排查', caps: ['trace.read'] },
  { path: '/channels', name: '渠道', caps: ['channel.read'] },
  { path: '/tenants', name: '租户', caps: ['tenant.read'] },
  { path: '/billing-details?section=bills', name: '账单', caps: ['bill.read'] },
].filter((item) => item.caps.some((c) => hasCap(c))))

const dailyRequests = computed(() => fillDays(usage.value, () => 1))
const promptTokens = computed(() => usage.value.reduce((n, it) => n + (Number(it.prompt_tokens) || 0), 0))
const completionTokens = computed(() => usage.value.reduce((n, it) => n + (Number(it.completion_tokens) || 0), 0))
const usageCapped = computed(() => usageTotal.value > usage.value.length)
const usageNote = computed(() => {
  if (!usageTotal.value) return '这 7 天还没有成功请求。'
  if (usageCapped.value) return `按最近 ${usage.value.length} 条成功请求画日分布，区间共 ${intFmt(usageTotal.value)} 条。更早的日期会偏低。`
  return `区间 ${intFmt(usageTotal.value)} 条已全部画入。`
})

const tenantName = computed(() => {
  const map = new Map()
  for (const t of tenants.value) map.set(String(t.id), t.name || `租户 #${t.id}`)
  return map
})

const modelBars = computed(() => topGroups(usage.value, (it) => it.model || '未知模型', (it) => it.total_tokens || 0))
const tenantBars = computed(() => topGroups(
  usage.value,
  (it) => it.tenant_name || tenantName.value.get(String(it.tenant_id)) || (it.tenant_id ? `租户 #${it.tenant_id}` : '未知租户'),
  (it) => it.total_tokens || 0,
))

const channelSlices = computed(() => {
  const counts = { 健康: 0, 不健康: 0, 熔断: 0, 未探活: 0, 停用: 0 }
  for (const item of channels.value) counts[channelBucket(item)] += 1
  return Object.entries(counts).map(([label, value]) => ({ label, value, color: channelColors[label] }))
})

const gpuCapacity = computed(() => {
  if (pools.value.length) return pools.value.reduce((n, it) => n + (Number(it.capacity) || 0), 0)
  return Number(health.value?.gpu_capacity) || 0
})
const gpuUsed = computed(() => {
  if (pools.value.length) return pools.value.reduce((n, it) => n + (Number(it.used) || 0), 0)
  return Number(health.value?.gpu_used) || 0
})
const gpuPct = computed(() => (gpuCapacity.value ? Math.min(100, Math.round((gpuUsed.value / gpuCapacity.value) * 100)) : 0))
const gpuMeter = computed(() => (gpuPct.value >= 90 ? 'danger' : gpuPct.value >= 80 ? 'warn' : ''))

const kpis = computed(() => {
  const out = []
  if (seen.tenants) {
    const active = tenants.value.filter((t) => t.status === 'active').length
    const grace = tenants.value.filter((t) => t.status === 'grace_period').length
    const stopped = tenants.value.filter((t) => t.status === 'suspended' || t.status === 'disabled').length
    const other = tenants.value.length - active - grace - stopped
    out.push({
      label: '活跃租户',
      value: intFmt(active),
      hint: `宽限 ${grace} · 停用 ${stopped}${other ? ` · 其它 ${other}` : ''}`,
      tone: stopped ? 'tone-warn' : '',
    })
  }
  if (seen.channels) {
    const healthy = channels.value.filter((c) => channelBucket(c) === '健康').length
    const bad = channels.value.filter((c) => ['不健康', '熔断'].includes(channelBucket(c))).length
    out.push({
      label: '健康渠道',
      value: `${healthy}/${channels.value.length}`,
      hint: channels.value.length ? (bad ? `${bad} 条异常` : '探活通过且未熔断') : '还没有渠道',
      tone: bad ? 'tone-danger' : '',
    })
  }
  if (seen.health && health.value) {
    const rate = Number(health.value.error_rate) || 0
    out.push({
      label: '错误率',
      value: `${(rate * 100).toFixed(2)}%`,
      hint: `${intFmt(health.value.requests || 0)} 次窗口请求`,
      tone: rate >= 0.05 ? 'tone-danger' : rate >= 0.01 ? 'tone-warn' : '',
    })
    const p99 = Number(health.value.p99_ms) || 0
    out.push({
      label: 'P99',
      value: intFmt(p99),
      unit: 'ms',
      hint: `QPS ${Number(health.value.qps || 0).toFixed(1)}`,
      tone: p99 >= 2000 ? 'tone-danger' : p99 >= 800 ? 'tone-warn' : '',
    })
  }
  if (seen.month && monthRequests.value != null) {
    out.push({
      label: '本月请求',
      value: intFmt(monthRequests.value),
      hint: '成功调用 · 不含 4xx/5xx',
    })
  }
  if (seen.alerts) {
    const red = alerts.value.filter((a) => a.severity === 'red').length
    out.push({
      label: '告警',
      value: intFmt(alerts.value.length),
      hint: red ? `${red} 条红色` : '当前 firing',
      tone: red ? 'tone-danger' : alerts.value.length ? 'tone-warn' : '',
    })
  }
  return out
})

const todos = computed(() => {
  const out = []
  if (seen.bills && payableTotal.value > 0) {
    const sum = payableItems.value.reduce((n, x) => n + receivableAmount(x), 0)
    const amount = payableComplete.value ? `，合计 ${sum.toFixed(4)}` : ''
    out.push({ text: `${payableTotal.value} 张账单待收${amount}`, to: '/billing-details?section=bills', tone: 'tone-warn' })
  }
  if (seen.orders && openOrderTotal.value > 0) {
    out.push({ text: `${openOrderTotal.value} 笔订单待支付`, to: '/orders', tone: '' })
  }
  if (seen.tasks && failedTaskTotal.value > 0) {
    out.push({ text: `${failedTaskTotal.value} 个开通失败`, to: '/provisioning', tone: 'tone-danger' })
  }
  if (health.value?.recon_mismatch) {
    out.push({ text: `对账差异 ${health.value.recon_mismatch}，只告警不改账`, to: '/health', tone: 'tone-danger' })
  }
  const kafkaDown = health.value && health.value.kafka_ok === false && health.value.kafka_error && health.value.kafka_error !== 'kafka brokers empty'
  if (kafkaDown) {
    out.push({ text: '计量管道不可见', to: hasCap('metering.read') ? '/pipeline' : '/health', tone: 'tone-warn' })
  } else if (health.value?.kafka_ok && (health.value.lag || 0) >= 200) {
    out.push({ text: `Kafka 积压 ${health.value.lag}`, to: hasCap('metering.read') ? '/pipeline' : '/health', tone: 'tone-warn' })
  }
  if (health.value?.open_breakers) {
    const to = hasCap('channel.health.read') ? '/routing' : '/health'
    out.push({ text: `${health.value.open_breakers} 条渠道熔断，不再被选路`, to, tone: 'tone-danger' })
  }
  return out
})

function depClass(ok) {
  if (ok === true) return ''
  if (ok === false) return 'tone-danger'
  return 'tone-warn'
}

const kafkaOff = computed(() => health.value?.kafka_error === 'kafka brokers empty')
const kafkaLabel = computed(() => {
  if (!health.value) return '—'
  if (health.value.kafka_ok) return '正常'
  if (kafkaOff.value) return '未配置'
  return '失败'
})
const kafkaClass = computed(() => {
  if (!health.value || kafkaOff.value) return 'tone-warn'
  return depClass(health.value.kafka_ok)
})

function mark(name, failed) {
  const next = new Set(misses.value)
  if (failed) next.add(name)
  else next.delete(name)
  misses.value = [...next]
}

async function load(liveOnly = false) {
  loading.value = true
  const jobs = []
  const track = (name, key, ok, run, apply) => {
    if (!ok) return
    jobs.push(run().then((data) => {
      apply(data)
      seen[key] = true
      mark(name, false)
    }).catch(() => mark(name, true)))
  }
  track('健康', 'health', hasCap('health.read'), () => api.health(), (data) => { health.value = data })
  track('告警', 'alerts', canAlert.value, () => api.listAlerts(), (data) => { alerts.value = data.items || [] })
  if (!liveOnly) {
    track('租户', 'tenants', hasCap('tenant.read'), () => api.listTenants(), (data) => { tenants.value = data.items || [] })
    track('渠道', 'channels', canChannel.value, () => api.listChannels(), (data) => { channels.value = data.items || [] })
    track('用量', 'usage', canUsage.value, () => api.listUsage(usageQuery(7)), (data) => {
      usage.value = data.items || []
      usageTotal.value = Number(data.total ?? usage.value.length)
    })
    track('本月请求', 'month', canUsage.value, () => api.listUsage(monthUsageQuery()), (data) => {
      monthRequests.value = Number(data.total || 0)
    })
    track('审计', 'audit', canAudit.value, () => api.listAudit('page=1&page_size=6'), (data) => { audit.value = data.items || [] })
    track('账单', 'bills', hasCap('bill.read'), () => collectStatus(api.listBills, payableStatuses), (data) => {
      const rows = (data.items || []).filter(isReceivable)
      payableItems.value = rows
      payableTotal.value = rows.length
      payableComplete.value = data.complete
    })
    track('订单', 'orders', hasCap('order.read'), () => api.listOrders('status=created&page_size=1'), (data) => {
      openOrderTotal.value = Number(data.total || 0)
    })
    track('开通', 'tasks', hasCap('provisioning.read'), () => collectStatus(api.listProvisioning, ['FAILED', 'ROLLED_BACK'], 1), (data) => {
      failedTaskTotal.value = data.total
    })
    track('计算池', 'pools', hasCap('compute.pool.read'), () => api.listComputePools(), (data) => { pools.value = data.items || [] })
  }
  try {
    await Promise.all(jobs)
    if (alive) updated.value = clock()
  } finally {
    if (alive) {
      loading.value = false
      settled.value = true
    }
  }
}

onMounted(() => load(false))
// Only the live panels (health, alerts) are refreshed; a failed panel backs off.
usePolling(failWhen(async () => {
  if (!loading.value) await load(true)
}, () => misses.value.includes('健康') || misses.value.includes('告警')), { interval: 30000 })
onUnmounted(() => {
  alive = false
})
</script>
