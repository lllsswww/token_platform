<template>
  <div class="login-log">
    <form v-if="staff" class="filter-board" @submit.prevent="apply">
      <label>
        用户 ID
        <input v-model="filters.user_id" placeholder="全部用户" inputmode="numeric" />
      </label>
      <label>
        入口
        <select v-model="filters.entry">
          <option value="">全部入口</option>
          <option value="portal">客户门户</option>
          <option value="console">管理控制台</option>
        </select>
      </label>
      <label>
        结果
        <select v-model="filters.result">
          <option value="">全部结果</option>
          <option value="ok">成功</option>
          <option value="fail">失败</option>
        </select>
      </label>
      <label>
        从
        <input v-model="filters.from" type="date" />
      </label>
      <label>
        到
        <input v-model="filters.to" type="date" />
      </label>
      <div class="filter-actions">
        <button class="btn" type="submit" :disabled="loading">筛选</button>
        <button class="btn secondary" type="button" @click="reset">重置</button>
      </div>
    </form>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>时间</th>
            <th v-if="staff">账号</th>
            <th>入口</th>
            <th>方式</th>
            <th>结果</th>
            <th>来源 IP</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="items.length === 0">
            <td :colspan="staff ? 6 : 5" class="muted">还没有登录记录。</td>
          </tr>
          <tr v-for="row in items" :key="row.id">
            <td>{{ row.created_at }}</td>
            <td v-if="staff">{{ row.user_name || row.login_name || '—' }}<span v-if="row.user_id" class="muted mono"> #{{ row.user_id }}</span></td>
            <td>{{ entryText(row.entry) }}</td>
            <td>{{ methodText(row.method) }}</td>
            <td>
              <span class="badge" :class="row.result === 'ok' ? 'on' : 'danger-badge'">{{ row.result === 'ok' ? '成功' : '失败' }}</span>
              <span v-if="row.reason" class="muted tiny"> {{ reasonText(row.reason) }}</span>
            </td>
            <td class="mono">{{ row.ip || '—' }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <div v-if="total > pageSize" class="toolbar">
      <button class="btn secondary btn-sm" type="button" :disabled="page <= 1" @click="page--; load()">上一页</button>
      <span class="muted">{{ page }} / {{ pages }}</span>
      <button class="btn secondary btn-sm" type="button" :disabled="page >= pages" @click="page++; load()">下一页</button>
    </div>
    <p class="muted tiny">登录记录只用于查看，不会据此拦截任何来源。</p>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'

// staff=false: the signed-in user's own records. staff=true: any user's, for audit.read.
const props = defineProps({ staff: { type: Boolean, default: false } })

const filters = ref({ user_id: '', entry: '', result: '', from: '', to: '' })
const items = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = 20
const loading = ref(false)
const error = ref('')
const pages = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))

const ENTRY = { portal: '客户门户', console: '管理控制台' }
const METHOD = { password: '密码', sms: '短信验证码', sso: '企业单点登录', ldap: 'LDAP', register: '注册' }
const REASON = {
  bad_credentials: '账号或密码不对',
  LOGIN_LOCKED: '连续输错被锁定',
  WRONG_ENTRY: '入口不对',
  ACCOUNT_DISABLED: '账号已停用',
  MEMBER_PENDING: '等待启用',
  CODE_EXPIRED: '验证码错误或已过期',
  PASSWORD_CHANGE_REQUIRED: '需先修改密码',
}
const entryText = (v) => ENTRY[v] || v || '—'
const methodText = (v) => METHOD[v] || v || '—'
const reasonText = (v) => REASON[v] || v

function dayStartISO(dateStr) {
  if (!dateStr) return ''
  const [y, m, d] = dateStr.split('-').map(Number)
  return y && m && d ? new Date(y, m - 1, d, 0, 0, 0).toISOString() : ''
}
function dayEndExclusiveISO(dateStr) {
  if (!dateStr) return ''
  const [y, m, d] = dateStr.split('-').map(Number)
  return y && m && d ? new Date(y, m - 1, d + 1, 0, 0, 0).toISOString() : ''
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const params = { page: page.value, page_size: pageSize }
    let data
    if (props.staff) {
      Object.assign(params, {
        user_id: filters.value.user_id,
        entry: filters.value.entry,
        result: filters.value.result,
        from: dayStartISO(filters.value.from),
        to: dayEndExclusiveISO(filters.value.to),
      })
      data = await api.listLoginLog(params)
    } else {
      data = await api.myLoginLog(params)
    }
    items.value = data.items || []
    total.value = data.total || 0
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

function apply() {
  page.value = 1
  load()
}
function reset() {
  filters.value = { user_id: '', entry: '', result: '', from: '', to: '' }
  page.value = 1
  load()
}

onMounted(load)
</script>
