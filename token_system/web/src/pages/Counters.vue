<template>
  <section class="card">
    <p class="lead tight">
      只读 Redis 计数，不是账单。RPM/TPM 看当前分钟，QPS 看当前秒，配额是本自然月已用请求次数。
    </p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="data && !data.redis" class="alert err">Redis 未连接，计数器为空。限流/配额在网关上会按故障策略放行或拒绝。</div>

    <div class="toolbar">
      <label class="inline-filter">
        <span class="muted">租户</span>
        <TenantSelect v-model="tenantId" :tenants="tenants" number clearable empty-label="不指定（只看全局）" placeholder="不指定（只看全局）" compact @change="onTenantChange" />
      </label>
      <label class="inline-filter">
        <span class="muted">API Key</span>
        <SearchSelect v-model="tokenId" :options="tokenFilterOptions" number clearable empty-label="不指定" placeholder="不指定" search-placeholder="搜索 API Key" compact @change="refresh" />
      </label>
      <label class="inline-filter">
        <span class="muted">模型</span>
        <input v-model="model" placeholder="public_model" @change="refresh" />
      </label>
      <label class="inline-filter">
        <span class="muted">用户</span>
        <input v-model="userId" type="number" min="1" placeholder="user_id" @change="refresh" />
      </label>
      <label class="inline-filter">
        <span class="muted">接口</span>
        <input v-model="apiPath" placeholder="/v1/chat/completions" @change="refresh" />
      </label>
      <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="refresh">刷新</button>
      <span class="muted" v-if="data">窗口 {{ formatWindow(data.window) }} · 账期 {{ data.period }}</span>
    </div>

    <div class="stat-grid" v-if="rateCards.length">
      <article v-for="card in rateCards" :key="card.metric + card.scope + card.scope_id + (card.public_model || '') + (card.algo || '')" class="stat-card">
        <div class="stat-kicker">{{ metricTitle(card.metric) }}</div>
        <div class="stat-value">
          <span class="mono">{{ card.unlimited ? '不限制' : card.used }}</span>
          <span v-if="!card.unlimited" class="stat-den">/ {{ card.threshold }}</span>
        </div>
        <div class="stat-sub">{{ layerLabel(card) }}</div>
        <div class="meter" :class="meterClass(card)" v-if="!card.unlimited">
          <span :style="{ width: pct(card.used, card.threshold) + '%' }"></span>
        </div>
      </article>
    </div>

    <h2 class="section-label">本月配额</h2>
    <div class="stat-grid" v-if="quotaCards.length">
      <article v-for="card in quotaCards" :key="'q' + card.scope + card.scope_id" class="stat-card">
        <div class="stat-kicker">请求次数</div>
        <div class="stat-value">
          <span class="mono">{{ card.unlimited ? '不限制' : card.used }}</span>
          <span v-if="!card.unlimited" class="stat-den">/ {{ card.limit_value }}</span>
        </div>
        <div class="stat-sub">{{ layerLabel(card) }} · 自然月</div>
        <div class="meter" :class="meterClass({ used: card.used, threshold: card.limit_value, unlimited: card.unlimited })" v-if="!card.unlimited">
          <span :style="{ width: pct(card.used, card.limit_value) + '%' }"></span>
        </div>
      </article>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { hasCap, session } from '../auth'
import { failWhen, usePolling } from '../composables/usePolling'
import TenantSelect from '../components/TenantSelect.vue'
import SearchSelect from '../components/SearchSelect.vue'
import { tokenOptions } from '../select-options'

const tenants = ref([])
const tokens = ref([])
const tenantId = ref(0)
const tokenId = ref(0)
const model = ref('')
const userId = ref('')
const apiPath = ref('')
const data = ref(null)
const error = ref('')
const loading = ref(false)
const tokensForTenant = computed(() => {
  if (!tenantId.value) return tokens.value
  return tokens.value.filter((t) => t.tenant_id === tenantId.value)
})
const tokenFilterOptions = computed(() => tokenOptions(tokensForTenant.value))

const rateCards = computed(() => data.value?.rates || [])
const quotaCards = computed(() => data.value?.quotas || [])

function metricTitle(m) {
  return { rpm: '当前分钟 RPM', qps: '当前秒 QPS', tpm: '当前分钟 TPM', concurrency: '进行中并发' }[m] || m
}

function layerLabel(card) {
  if (card.unlimited) return '未配置规则'
  const modelBit = card.public_model ? ` · ${card.public_model}` : ''
  const algo = card.algo && card.algo !== 'fixed' ? ` · ${card.algo}` : ''
  if (card.scope === 'global') return '全平台' + algo
  if (card.scope === 'tenant') return `租户 #${card.scope_id}` + algo
  if (card.scope === 'token') return `API Key #${card.scope_id}` + algo
  if (card.scope === 'tenant_model') return `租户 #${card.scope_id}${modelBit}` + algo
  if (card.scope === 'token_model') return `API Key #${card.scope_id}${modelBit}` + algo
  if (card.scope === 'user') return `用户 #${card.scope_id}` + algo
  if (card.scope === 'api') return `接口 ${card.public_model || ''}` + algo
  return (card.scope || '') + algo
}

function pct(used, limit) {
  if (!limit) return 0
  return Math.min(100, Math.round((used / limit) * 100))
}

function meterClass(card) {
  if (card.unlimited) return ''
  const p = pct(card.used, card.threshold)
  if (p >= 90) return 'danger'
  if (p >= 80) return 'warn'
  return ''
}

function formatWindow(w) {
  if (!w || String(w).length < 12) return w || '-'
  const s = String(w)
  return `${s.slice(0, 4)}-${s.slice(4, 6)}-${s.slice(6, 8)} ${s.slice(8, 10)}:${s.slice(10, 12)}`
}

async function loadLookups() {
  if (hasCap('tenant.read')) {
    try { tenants.value = (await api.listTenants()).items || [] } catch { tenants.value = [] }
  }
  if (hasCap('token.read')) {
    try { tokens.value = (await api.listTokens('active')).items || [] } catch { tokens.value = [] }
  }
  if (session.data_scope?.type === 'tenant' && session.data_scope.tenant_id) {
    tenantId.value = session.data_scope.tenant_id
  }
}

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const q = new URLSearchParams()
    if (tenantId.value) q.set('tenant_id', String(tenantId.value))
    if (tokenId.value) q.set('token_id', String(tokenId.value))
    if (model.value.trim()) q.set('model', model.value.trim())
    if (Number(userId.value) > 0) q.set('user_id', String(Number(userId.value)))
    if (apiPath.value.trim()) q.set('api', apiPath.value.trim())
    data.value = await api.getCounters(q.toString())
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

function onTenantChange() {
  tokenId.value = 0
  refresh()
}

onMounted(async () => {
  try {
    await loadLookups()
    await refresh()
  } catch (e) {
    error.value = e.message
  }
})
usePolling(failWhen(refresh, () => !!error.value), { interval: 5000 })
</script>
