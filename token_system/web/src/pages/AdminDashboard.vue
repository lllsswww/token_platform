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
        <button class="btn secondary btn-sm" type="button" :disabled="refreshing" @click="load">刷新</button>
      </div>
    </header>

    <div v-if="quick.length" class="dash-actions">
      <router-link v-for="item in quick" :key="item.path" :to="item.path">{{ item.name }}</router-link>
    </div>

    <section v-if="kpis.length" class="dash-kpis" aria-label="运营指标">
      <article
        v-for="k in kpis"
        :key="k.label"
        class="kpi"
        :class="[k.tone, { 'kpi-pending': k.pending }]"
        :data-kpi="k.label"
      >
        <div class="stat-kicker">{{ k.label }}</div>
        <div class="kpi-value">{{ k.value }}<span v-if="k.unit" class="stat-den">{{ k.unit }}</span></div>
        <p class="stat-sub">{{ k.hint }}</p>
        <button v-if="k.retry" class="btn secondary btn-sm kpi-retry" type="button" data-panel-retry @click="k.retry.load()">重试</button>
      </article>
    </section>

    <div class="dash-grid">
      <section v-if="canUsage" class="dash-panel" :class="canChannel ? 'span-8' : 'span-12'" data-panel="usage-day">
        <header class="dash-panel-head">
          <h2>{{ rangeTitle }}调用</h2>
          <div class="dash-panel-tools">
            <span class="muted tiny">柱状图 · 成功请求数</span>
            <RangeSwitch v-model="range" />
          </div>
        </header>
        <PanelState :panel="usageDay" label="调用统计">
          <BarChart :series="dailyRequests" :aria="`${rangeTitle}成功请求柱状图`" />
          <div class="stack-row">
            <span>Token</span>
            <div class="stack" role="img" :aria-label="`输入 ${promptTokens}，输出 ${completionTokens}`">
              <span class="stack-a" :style="{ flex: promptTokens }"></span>
              <span class="stack-b" :style="{ flex: completionTokens }"></span>
            </div>
            <span class="muted tiny">输入 {{ intFmt(promptTokens) }} · 输出 {{ intFmt(completionTokens) }}</span>
          </div>
          <p class="muted tiny" data-usage-note>{{ note }}用量没有金额，费用看账单。</p>
        </PanelState>
      </section>

      <section v-if="canChannel" class="dash-panel" :class="canUsage ? 'span-4' : 'span-6'" data-panel="channels">
        <header class="dash-panel-head">
          <h2>渠道状态</h2>
          <span class="muted tiny">环形图</span>
        </header>
        <PanelState :panel="channels" label="渠道" :lines="3">
          <DonutChart :slices="channelSlices" center="渠道" aria="渠道状态分布" />
        </PanelState>
        <router-link v-if="hasCap('channel.health.read')" class="usage-link" to="/channels?panel=observe">打开路由状态</router-link>
      </section>

      <section v-if="canUsage" class="dash-panel span-6" data-panel="usage-model">
        <header class="dash-panel-head">
          <h2>模型用量</h2>
          <span class="muted tiny">条形图 · Token · {{ rangeInfo(range).label }}</span>
        </header>
        <PanelState :panel="usageModel" label="模型用量">
          <HBarList :items="modelBars" aria="模型 Token 条形图" />
        </PanelState>
      </section>

      <section v-if="canUsage" class="dash-panel span-6" data-panel="usage-tenant">
        <header class="dash-panel-head">
          <h2>租户用量</h2>
          <span class="muted tiny">条形图 · Token · {{ rangeInfo(range).label }}</span>
        </header>
        <PanelState :panel="usageTenant" label="租户用量">
          <HBarList :items="tenantBars" aria="租户 Token 条形图" />
        </PanelState>
      </section>

      <section class="dash-panel" :class="canAudit ? 'span-5' : 'span-12'" data-panel="ops">
        <header class="dash-panel-head">
          <h2>运行与待办</h2>
          <router-link v-if="canAlert" class="usage-link" to="/alerts">告警</router-link>
        </header>
        <PanelState v-if="canHealth" :panel="health" label="健康检查" :lines="2">
          <div class="dep-row">
            <span class="dep-pill" :class="depClass(healthData.mysql_ok)">MySQL {{ healthData.mysql_ok ? '正常' : '失败' }}</span>
            <span class="dep-pill" :class="depClass(healthData.redis_ok)">Redis {{ healthData.redis_ok ? '正常' : '失败' }}</span>
            <span class="dep-pill" :class="kafkaClass">Kafka {{ kafkaLabel }}</span>
          </div>
        </PanelState>
        <div v-if="gpuCapacity" class="gpu-block">
          <div class="hbar-meta">
            <span>GPU 占用</span>
            <span class="mono">{{ gpuUsed }} / {{ gpuCapacity }}</span>
          </div>
          <div class="meter" :class="gpuMeter">
            <span :style="{ width: gpuPct + '%' }"></span>
          </div>
        </div>
        <p v-if="canPools && pools.status === 'error'" class="panel-err" role="alert" data-panel-error>
          <span>计算池没有加载：{{ pools.error }}</span>
          <button class="btn secondary btn-sm" type="button" data-panel-retry @click="pools.load()">重试</button>
        </p>
        <ul class="todo-list" data-todos>
          <li v-for="item in todos" :key="item.key" :class="item.tone">
            <router-link v-if="item.to" :to="item.to">{{ item.text }}</router-link>
            <span v-else>{{ item.text }}</span>
          </li>
          <li v-if="!todoSettled" class="muted" data-todos-loading>正在汇总…</li>
          <li v-else-if="!todos.length && !todoFailures.length" class="muted">没有需要立刻处理的账、开通或告警。</li>
        </ul>
        <p v-for="f in todoFailures" :key="f.label" class="panel-err" role="alert" data-panel-error>
          <span>{{ f.label }}没有加载：{{ f.panel.error }}</span>
          <button class="btn secondary btn-sm" type="button" data-panel-retry @click="f.panel.load()">重试</button>
        </p>
        <ul v-if="alertItems.length" class="feed" data-alerts>
          <li v-for="a in alertItems.slice(0, ALERT_ROWS)" :key="a.id" :title="a.detail">
            <span class="badge" :class="a.severity === 'red' ? 'danger-badge' : 'warn'">{{ severityLabel(a.severity) }}</span>
            <router-link v-if="alertLink(a)" :to="a.link">{{ a.title }}</router-link>
            <span v-else>{{ a.title }}</span>
          </li>
          <li v-if="alertItems.length > ALERT_ROWS" class="muted tiny">还有 {{ alertItems.length - ALERT_ROWS }} 条，见告警页。</li>
        </ul>
      </section>

      <section v-if="canAudit" class="dash-panel span-7" data-panel="audit">
        <header class="dash-panel-head">
          <h2>最近变更</h2>
          <router-link class="usage-link" to="/audit">审计</router-link>
        </header>
        <PanelState :panel="audit" label="审计" :lines="5">
          <ul v-if="auditItems.length" class="feed">
            <li v-for="row in auditItems" :key="row.id || row.created_at + row.action">
              <span class="muted tiny">{{ shortTime(row.created_at) }}</span>
              <span>{{ row.actor_name || row.actor_user_id || '系统' }}</span>
              <span class="mono">{{ row.action }}</span>
            </li>
          </ul>
          <p v-else class="muted tiny">还没有审计记录。</p>
        </PanelState>
      </section>
    </div>

    <DashCatalog />
  </div>
</template>

<script setup>
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { capacityTone, linkAllowed, severityLabel, todoRows } from '../alert-view'
import { session, hasCap, scopeLabel } from '../auth'
import { failWhen, usePolling } from '../composables/usePolling'
import { usePanel } from '../composables/usePanel'
import BarChart from '../components/BarChart.vue'
import HBarList from '../components/HBarList.vue'
import DonutChart from '../components/DonutChart.vue'
import DashCatalog from '../components/DashCatalog.vue'
import PanelState from '../components/PanelState.vue'
import RangeSwitch from '../components/RangeSwitch.vue'
import {
  hello, clock, shortTime, intFmt, monthUsageQuery,
  channelBucket, channelColors, collectStatus, isReceivable, payableStatuses, receivableAmount,
} from '../dashboard-util'
import {
  DEFAULT_USAGE_RANGE, rangeInfo, usageSummaryQuery, seriesFromBuckets, barsFromGroups, usageNote,
} from '../usage-summary'

const router = useRouter()
// How many alerts the panel lists; the alert page has the rest.
const ALERT_ROWS = 6
// The model and tenant rankings show this many rows, then "其他".
const RANK_ROWS = 5

const canUsage = computed(() => hasCap('usage.read'))
const canChannel = computed(() => hasCap('channel.read'))
const canAlert = computed(() => hasCap('alert.read'))
const canAudit = computed(() => hasCap('audit.read'))
const canHealth = computed(() => hasCap('health.read'))
const canTenants = computed(() => hasCap('tenant.read'))
const canBills = computed(() => hasCap('bill.read'))
const canPools = computed(() => hasCap('compute.pool.read'))
const scope = computed(() => scopeLabel())

// Every block is its own panel: it loads, fails and retries alone.
const health = usePanel(() => api.health(), { enabled: () => hasCap('health.read') })
const alerts = usePanel(() => api.listAlerts(), { enabled: () => hasCap('alert.read') })
const tenants = usePanel(() => api.listTenants(), { enabled: () => hasCap('tenant.read') })
const channels = usePanel(() => api.listChannels(), { enabled: () => hasCap('channel.read') })
const month = usePanel(() => api.listUsage(monthUsageQuery()), { enabled: () => hasCap('usage.read') })
const audit = usePanel(() => api.listAudit('page=1&page_size=6'), { enabled: () => hasCap('audit.read') })
const bills = usePanel(() => collectStatus(api.listBills, payableStatuses), { enabled: () => hasCap('bill.read') })
const pools = usePanel(() => api.listComputePools(), { enabled: () => hasCap('compute.pool.read') })

// The time range drives the three usage panels, which read the server's SQL
// aggregate (GET /usage/summary), so the numbers cover every request of the
// range, not the last page of them.
const range = ref(DEFAULT_USAGE_RANGE)
const usageDay = usePanel(() => api.usageSummary(usageSummaryQuery(range.value)), { enabled: () => hasCap('usage.read') })
const usageModel = usePanel(() => api.usageSummary(usageSummaryQuery(range.value, 'model', { limit: RANK_ROWS })), { enabled: () => hasCap('usage.read') })
const usageTenant = usePanel(() => api.usageSummary(usageSummaryQuery(range.value, 'tenant', { limit: RANK_ROWS })), { enabled: () => hasCap('usage.read') })

const updated = ref('')
const refreshing = ref(false)
let alive = true

const quick = computed(() => [
  { path: '/health', name: '健康', caps: ['health.read'] },
  { path: '/alerts', name: '告警', caps: ['alert.read'] },
  { path: '/traces', name: '请求排查', caps: ['trace.read'] },
  { path: '/channels', name: '渠道', caps: ['channel.read'] },
  { path: '/tenants', name: '租户', caps: ['tenant.read'] },
  { path: '/billing-details?section=bills', name: '账单', caps: ['bill.read'] },
].filter((item) => item.caps.some((c) => hasCap(c))))

const rangeTitle = computed(() => rangeInfo(range.value).title)
const dailyRequests = computed(() => seriesFromBuckets(usageDay.data?.items, 'requests'))
const promptTokens = computed(() => Number(usageDay.data?.totals?.prompt_tokens) || 0)
const completionTokens = computed(() => Number(usageDay.data?.totals?.completion_tokens) || 0)
const note = computed(() => usageNote(usageDay.data?.totals, range.value))
const modelBars = computed(() => barsFromGroups(usageModel.data, 'total_tokens', (it) => it.label || it.key || '未知模型'))
const tenantBars = computed(() => barsFromGroups(usageTenant.data, 'total_tokens'))

const healthData = computed(() => health.data || {})
const tenantItems = computed(() => tenants.data?.items || [])
const channelItems = computed(() => channels.data?.items || [])
const alertItems = computed(() => alerts.data?.items || [])
const auditItems = computed(() => audit.data?.items || [])
const poolItems = computed(() => pools.data?.items || [])

const channelSlices = computed(() => {
  const counts = { 健康: 0, 不健康: 0, 熔断: 0, 未探活: 0, 停用: 0 }
  for (const item of channelItems.value) counts[channelBucket(item)] += 1
  return Object.entries(counts).map(([label, value]) => ({ label, value, color: channelColors[label] }))
})

const gpuCapacity = computed(() => {
  if (poolItems.value.length) return poolItems.value.reduce((n, it) => n + (Number(it.capacity) || 0), 0)
  return Number(healthData.value.gpu_capacity) || 0
})
const gpuUsed = computed(() => {
  if (poolItems.value.length) return poolItems.value.reduce((n, it) => n + (Number(it.used) || 0), 0)
  return Number(healthData.value.gpu_used) || 0
})
const gpuPct = computed(() => (gpuCapacity.value ? Math.min(100, Math.round((gpuUsed.value / gpuCapacity.value) * 100)) : 0))
// The limit is the server's CAPACITY_ALERT_PCT, so the meter turns red together with the alert.
const gpuMeter = computed(() => capacityTone(gpuPct.value, healthData.value.capacity_alert_pct))

// A KPI card follows its panel: a placeholder while it loads, a retry button
// when it failed and has nothing to show, the number otherwise.
function kpi(panel, label, build) {
  if (panel.loaded) return build(panel.data)
  if (panel.status === 'error') {
    return { label, value: '—', hint: `${label}没有加载`, tone: 'tone-warn', retry: panel }
  }
  return { label, value: '…', hint: '加载中', pending: true }
}

const kpis = computed(() => {
  const out = []
  if (canTenants.value) {
    out.push(kpi(tenants, '活跃租户', (data) => {
      const rows = data?.items || []
      const active = rows.filter((t) => t.status === 'active').length
      const grace = rows.filter((t) => t.status === 'grace_period').length
      const stopped = rows.filter((t) => t.status === 'suspended' || t.status === 'disabled').length
      const other = rows.length - active - grace - stopped
      return {
        label: '活跃租户',
        value: intFmt(active),
        hint: `宽限 ${grace} · 停用 ${stopped}${other ? ` · 其它 ${other}` : ''}`,
        tone: stopped ? 'tone-warn' : '',
      }
    }))
  }
  if (canChannel.value) {
    out.push(kpi(channels, '健康渠道', (data) => {
      const rows = data?.items || []
      const healthy = rows.filter((c) => channelBucket(c) === '健康').length
      const bad = rows.filter((c) => ['不健康', '熔断'].includes(channelBucket(c))).length
      return {
        label: '健康渠道',
        value: `${healthy}/${rows.length}`,
        hint: rows.length ? (bad ? `${bad} 条异常` : '探活通过且未熔断') : '还没有渠道',
        tone: bad ? 'tone-danger' : '',
      }
    }))
  }
  if (canHealth.value) {
    const errorRate = kpi(health, '错误率', (h) => {
      if (h?.metrics_ok === false || h?.window_ok === false) {
        return { label: '错误率', value: '无数据', hint: '近 5 分钟口径未齐', tone: 'tone-warn' }
      }
      const rate = Number(h?.error_rate) || 0
      const hint = h?.window_idle ? '近 5 分钟没有请求' : `近 5 分钟 ${intFmt(h?.requests || 0)} 次`
      return {
        label: '错误率',
        value: `${(rate * 100).toFixed(2)}%`,
        hint,
        tone: rate >= 0.05 ? 'tone-danger' : rate >= 0.01 ? 'tone-warn' : '',
      }
    })
    const p99 = kpi(health, '慢请求耗时', (h) => {
      if (h?.metrics_ok === false) {
        return { label: '慢请求耗时', value: '无数据', hint: '网关指标取不到', tone: 'tone-warn' }
      }
      const ms = Number(h?.p99_ms) || 0
      return {
        label: '慢请求耗时',
        value: intFmt(ms),
        unit: '毫秒',
        hint: `QPS ${Number(h?.qps || 0).toFixed(1)}`,
        tone: ms >= 2000 ? 'tone-danger' : ms >= 800 ? 'tone-warn' : '',
      }
    })
    out.push(errorRate, p99)
  }
  if (canUsage.value) {
    out.push(kpi(month, '本月请求', (data) => ({
      label: '本月请求',
      value: intFmt(Number(data?.total || 0)),
      hint: '成功调用 · 不含 4xx/5xx',
    })))
  }
  if (canAlert.value) {
    out.push(kpi(alerts, '告警', (data) => {
      const rows = data?.items || []
      const red = rows.filter((a) => a.severity === 'red').length
      return {
        label: '告警',
        value: intFmt(rows.length),
        hint: red ? `${red} 条红色` : '当前 firing',
        tone: red ? 'tone-danger' : rows.length ? 'tone-warn' : '',
      }
    }))
  }
  return out
})

// Work an operator can act on: receivable bills (the billing service owns them)
// plus the todos the server computes next to the alerts. Faults (reconciliation,
// Kafka, breakers, resources) are alerts and are listed below with their links;
// no threshold is decided in this file.
const todos = computed(() => {
  const out = []
  if (bills.loaded) {
    const rows = (bills.data?.items || []).filter(isReceivable)
    if (rows.length > 0) {
      const sum = rows.reduce((n, x) => n + receivableAmount(x), 0)
      const amount = bills.data.complete ? `，合计 ${sum.toFixed(4)}` : ''
      out.push({
        key: 'todo:bills',
        text: `${rows.length} 张账单待收${amount}`,
        to: linkAllowed(router, '/billing-details?section=bills', hasCap) ? '/billing-details?section=bills' : null,
        tone: 'tone-warn',
      })
    }
  }
  if (alerts.loaded) out.push(...todoRows(alerts.data?.todos || [], router, hasCap))
  return out
})

const todoSources = computed(() => [
  { label: '告警', panel: alerts, on: canAlert.value },
  { label: '账单', panel: bills, on: canBills.value },
].filter((s) => s.on))
// "nothing to do" is only said once every source has answered or failed.
const todoSettled = computed(() => todoSources.value.every((s) => s.panel.loaded || s.panel.status === 'error'))
const todoFailures = computed(() => todoSources.value.filter((s) => s.panel.status === 'error' && !s.panel.loaded))

function alertLink(a) {
  return linkAllowed(router, a.link, hasCap)
}

function depClass(ok) {
  if (ok === true) return ''
  if (ok === false) return 'tone-danger'
  return 'tone-warn'
}

// Reported by the server: no broker is configured, which is not a failure.
const kafkaOff = computed(() => healthData.value.kafka_configured === false)
const kafkaLabel = computed(() => {
  if (!health.loaded) return '—'
  if (healthData.value.kafka_ok) return '正常'
  if (kafkaOff.value) return '未配置'
  return '失败'
})
const kafkaClass = computed(() => {
  if (!health.loaded || kafkaOff.value) return 'tone-warn'
  return depClass(healthData.value.kafka_ok)
})

const every = [health, alerts, tenants, channels, month, audit, bills, pools, usageDay, usageModel, usageTenant]
const live = [health, alerts]

function stamp() {
  if (alive) updated.value = clock()
}

// Full refresh: every panel reloads on its own; the ones with content keep it
// on screen meanwhile.
async function load() {
  refreshing.value = true
  try {
    await Promise.all(every.map((p) => p.load({ silent: true })))
  } finally {
    if (alive) refreshing.value = false
    stamp()
  }
}

// Switching the range replaces the question: forget the old numbers first.
watch(range, () => {
  const panels = [usageDay, usageModel, usageTenant]
  panels.forEach((p) => p.reset())
  panels.forEach((p) => p.load())
})

onMounted(load)
// Only the live panels (health, alerts) are refreshed; a failed panel backs off.
usePolling(failWhen(async () => {
  if (refreshing.value) return
  await Promise.all(live.map((p) => p.load({ silent: true })))
  stamp()
}, () => live.some((p) => p.status === 'error')), { interval: 30000 })

onUnmounted(() => {
  alive = false
  every.forEach((p) => p.reset())
})
</script>
