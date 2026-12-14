<template>
  <section class="card">
    <form class="filter-board" @submit.prevent="apply">
      <label>
        操作者
        <SearchSelect
          v-if="users.length"
          v-model="filters.actor_user_id"
          :options="userOptions"
          placeholder="全部操作者"
          search-placeholder="搜索账号"
          clearable
          empty-label="全部操作者"
        />
        <input v-else v-model="filters.actor_user_id" placeholder="用户 ID" inputmode="numeric" />
      </label>
      <label>
        动作
        <SearchSelect
          v-model="filters.action"
          :options="actionOptions"
          placeholder="全部动作"
          search-placeholder="搜索动作"
          clearable
          empty-label="全部动作"
        />
      </label>
      <label>
        从
        <input v-model="filters.from" type="date" data-audit-from />
      </label>
      <label>
        到
        <input v-model="filters.to" type="date" data-audit-to />
      </label>
      <div class="filter-actions">
        <button class="btn" type="submit" :disabled="loading">筛选</button>
        <button class="btn secondary" type="button" @click="reset">重置</button>
        <CsvExportButton filename="审计" :columns="exportColumns" :rows="items" :fetch-page="fetchExportPage" async-kind="audit" :export-filters="exportFilters" date-label="操作时间" />
      </div>
    </form>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>时间</th>
            <th>操作者</th>
            <th>动作</th>
            <th>对象</th>
            <th>结果</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="items.length === 0">
            <td colspan="5" class="muted">没有审计记录。改渠道、吊销 Key、发布价格、确认充值或改能力映射后会出现。</td>
          </tr>
          <template v-for="row in items" :key="row.id">
            <tr>
              <td>{{ row.created_at }}</td>
              <td>{{ row.actor_name || row.actor_user_id }}</td>
              <td class="mono">{{ row.action }}</td>
              <td>
                <span>{{ row.target_type }}</span>
                <span v-if="row.target_id" class="muted mono"> {{ row.target_id }}</span>
              </td>
              <td>
                <span class="badge" :class="row.result === 'ok' ? 'on' : 'danger-badge'">{{ row.result }}</span>
                <button class="btn link btn-sm" type="button" @click="openId = openId === row.id ? 0 : row.id">{{ openId === row.id ? '收起' : '详情' }}</button>
              </td>
            </tr>
            <tr v-if="openId === row.id">
              <td colspan="5">
                <div class="muted tiny">原因 {{ row.reason || '—' }} · IP {{ row.ip || '—' }} · 请求编号 <span class="mono">{{ row.request_id || '—' }}</span></div>
                <div class="audit-diff">
                  <div>
                    <div class="muted tiny">变更前</div>
                    <pre class="mono">{{ pretty(row.before) }}</pre>
                  </div>
                  <div>
                    <div class="muted tiny">变更后</div>
                    <pre class="mono">{{ pretty(row.after) }}</pre>
                  </div>
                </div>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>
    <div class="toolbar" v-if="total > pageSize">
      <button class="btn secondary btn-sm" type="button" :disabled="page <= 1" @click="page--; load()">上一页</button>
      <span class="muted">{{ page }} / {{ pages }}</span>
      <button class="btn secondary btn-sm" type="button" :disabled="page >= pages" @click="page++; load()">下一页</button>
    </div>
    <h2 class="section-label">登录记录</h2>
    <p class="muted tiny">门户和控制台的登录、失败尝试和注册。与上面的操作审计分开保存，只用于查看。</p>
    <LoginLogPanel staff />
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import SearchSelect from '../components/SearchSelect.vue'
import CsvExportButton from '../components/CsvExportButton.vue'
import LoginLogPanel from '../components/LoginLogPanel.vue'
import { namedOptions, stringOptions } from '../select-options'

const exportColumns = [
  { title: '时间', key: 'created_at' },
  { title: '操作者', get: (r) => r.actor_name || r.actor_user_id },
  { title: '动作', key: 'action' },
  { title: '对象类型', key: 'target_type' },
  { title: '对象', key: 'target_id' },
  { title: '结果', key: 'result' },
  { title: '原因', key: 'reason' },
  { title: 'IP', key: 'ip' },
  { title: '请求编号', key: 'request_id' },
]

const filters = ref({ actor_user_id: '', action: '', from: '', to: '' })
const actionChoices = ref([])
const openId = ref(0)
const items = ref([])
const users = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const loading = ref(false)
const error = ref('')
const pages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))
const userOptions = computed(() => namedOptions(users.value))
const actionOptions = computed(() => stringOptions(actionChoices.value))

function dayStartISO(dateStr) {
  if (!dateStr) return ''
  const [y, m, d] = dateStr.split('-').map(Number)
  if (!y || !m || !d) return ''
  return new Date(y, m - 1, d, 0, 0, 0).toISOString()
}
function dayEndExclusiveISO(dateStr) {
  if (!dateStr) return ''
  const [y, m, d] = dateStr.split('-').map(Number)
  if (!y || !m || !d) return ''
  return new Date(y, m - 1, d + 1, 0, 0, 0).toISOString()
}

function auditQuery(pageNo, size, from, to) {
  const q = new URLSearchParams()
  q.set('page', String(pageNo))
  q.set('page_size', String(size))
  if (filters.value.actor_user_id) q.set('actor_user_id', filters.value.actor_user_id)
  if (filters.value.action) q.set('action', filters.value.action)
  const fromISO = from || dayStartISO(filters.value.from)
  const toISO = to || dayEndExclusiveISO(filters.value.to)
  if (fromISO) q.set('from', fromISO)
  if (toISO) q.set('to', toISO)
  return q.toString()
}

// Full export: the same operator, action and page window. The panel's dates replace the page window.
function exportFilters(win) {
  const query = {}
  if (filters.value.actor_user_id) query.actor_user_id = String(filters.value.actor_user_id)
  if (filters.value.action) query.action = filters.value.action
  const from = (win && win.from) || dayStartISO(filters.value.from)
  const to = (win && win.to) || dayEndExclusiveISO(filters.value.to)
  if (from) query.from = from
  if (to) query.to = to
  return query
}

function pretty(value) {
  if (value == null || value === '') return '—'
  if (typeof value === 'string') return value
  try {
    return JSON.stringify(value, null, 2)
  } catch {
    return String(value)
  }
}

// one page of the CSV export: the same operator and action filters, the chosen dates
function fetchExportPage({ page: pageNo, pageSize: size, from, to }) {
  return api.listAudit(auditQuery(pageNo, size, from, to))
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const data = await api.listAudit(auditQuery(page.value, pageSize))
    items.value = data.items || []
    total.value = data.total || 0
    if (Array.isArray(data.actions)) actionChoices.value = data.actions
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

function apply() {
  page.value = 1
  openId.value = 0
  load()
}
function reset() {
  filters.value = { actor_user_id: '', action: '', from: '', to: '' }
  openId.value = 0
  page.value = 1
  load()
}

onMounted(async () => {
  if (hasCap('iam.read')) {
    try {
      const data = await api.listUsers()
      users.value = data.items || data || []
      if (!Array.isArray(users.value)) users.value = []
    } catch {
      users.value = []
    }
  }
  await load()
})
</script>

<style>
.audit-diff { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; margin-top: 8px; }
.audit-diff pre { white-space: pre-wrap; margin: 0; max-height: 16rem; overflow: auto; }
</style>
