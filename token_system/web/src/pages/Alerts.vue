<template>
  <section class="card">
    <p class="lead tight">运维当前 firing。平台依赖、资源侧（开通、GPU 池、库存、价格、算力、实名）都在这里；阈值由服务端配置。客户站内信在通知，不嵌在本页。</p>
    <div class="toolbar alert-filters">
      <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="refresh">刷新</button>
      <label class="inline-filter">级别
        <select v-model="severity" data-filter-severity>
          <option value="">全部</option>
          <option value="red">红（{{ counts.red }}）</option>
          <option value="yellow">黄（{{ counts.yellow }}）</option>
        </select>
      </label>
      <label class="inline-filter">来源
        <select v-model="source" data-filter-source>
          <option value="">全部</option>
          <option v-for="s in sources" :key="s.value" :value="s.value">{{ s.label }}</option>
        </select>
      </label>
      <span class="muted" data-count>{{ shown.length }}{{ shown.length === items.length ? '' : ` / ${items.length}` }} 条</span>
    </div>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="!loading && items.length === 0" class="empty-board" style="padding:36px 8px;">
      <p class="lead">没有 firing 告警。</p>
    </div>
    <div v-else-if="!loading && shown.length === 0" class="empty-board" style="padding:36px 8px;" data-no-match>
      <p class="lead">没有符合筛选条件的告警。</p>
    </div>
    <ul class="alert-list">
      <li v-for="a in shown" :key="a.id" :class="tone(a.severity)" data-alert>
        <div class="alert-head">
          <span class="badge" :class="a.severity === 'red' ? 'danger-badge' : 'warn'">{{ severityLabel(a.severity) }}</span>
          <strong>{{ a.title }}</strong>
          <span class="badge off" data-source>{{ sourceLabel(a.source) }}</span>
          <span class="muted tiny mono">{{ a.id }}</span>
        </div>
        <p>{{ a.detail }}</p>
        <p v-if="a.runbook" class="alert-runbook" data-runbook>处置：{{ a.runbook }}</p>
        <div class="muted tiny">
          自 {{ formatSince(a.since) }}
          <template v-if="a.link">
            ·
            <router-link v-if="allowed(a.link)" :to="a.link" data-link>查看</router-link>
            <span v-else class="muted" data-link-denied title="当前账号没有打开该页面的权限">{{ a.link }}</span>
          </template>
        </div>
      </li>
    </ul>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { hasCap } from '../auth'
import {
  alertSources, countBySeverity, filterAlerts, formatSince, linkAllowed, severityLabel, severityTone, sourceLabel,
} from '../alert-view'
import { failWhen, usePolling } from '../composables/usePolling'

const router = useRouter()
const items = ref([])
const error = ref('')
const loading = ref(false)
const severity = ref('')
const source = ref('')

const counts = computed(() => countBySeverity(items.value))
const sources = computed(() => alertSources(items.value))
const shown = computed(() => filterAlerts(items.value, { severity: severity.value, source: source.value }))

const tone = severityTone
const allowed = (link) => linkAllowed(router, link, hasCap)

async function refresh() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listAlerts()
    items.value = data.items || []
    // a filter that no longer matches anything (the source recovered) must not hide the whole list
    if (source.value && !sources.value.some((s) => s.value === source.value)) source.value = ''
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

onMounted(refresh)
usePolling(failWhen(refresh, () => !!error.value), { interval: 8000 })
</script>
