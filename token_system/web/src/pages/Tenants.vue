<template>
  <section class="card">
    <DataTable
      :columns="columns"
      v-bind="list.bind"
      row-key="id"
      search-placeholder="搜索租户名称或编号"
      empty-text="还没有租户"
      @page="list.goPage"
      @sort="list.sortBy"
      @search="list.search"
      @retry="list.reload"
    >
      <template #toolbar>
        <button v-if="canCreate" class="btn" type="button" @click="startCreate">新建租户</button>
        <CsvExportButton filename="租户" :columns="exportColumns" :rows="list.items" :fetch-page="list.fetchRange" async-kind="tenant" :export-filters="exportFilters" />
      </template>

      <template #above>
        <form v-if="editing" class="inset-form" @submit.prevent="save">
          <div class="grid2">
            <div>
              <label>名称</label>
              <input v-model="form.name" required placeholder="默认租户" />
            </div>
            <div>
              <label>出账周期</label>
              <select v-model="form.billing_cycle">
                <option v-for="c in billingCycles" :key="c.value" :value="c.value">{{ c.label }}</option>
              </select>
              <p class="muted tiny">{{ cycleHint(form.billing_cycle) }} 已出账单按当时账期保留。按时、按分只做用量汇总，不会每分钟出账单。</p>
            </div>
            <div>
              <label>计量窗口</label>
              <select v-model="form.metering_window">
                <option v-for="c in meteringWindows" :key="c.value" :value="c.value">{{ c.label }}</option>
              </select>
              <p class="muted tiny">{{ windowHint(form.metering_window) }}</p>
            </div>
            <div>
              <label>结算币种</label>
              <SearchSelect
                v-model="form.settlement_currency"
                :options="currencyOptions"
                placeholder="选择结算币种"
                search-placeholder="搜索币种、国家或代码"
                required
              />
            </div>
          </div>
          <p class="muted tiny" style="margin-top:10px;">状态不在这里改。停用走「停用」，欠费恢复走充值入账，不要直接改成启用。</p>
          <div class="actions" style="margin-top: 14px;">
            <button class="btn secondary" type="button" @click="editing = false">取消</button>
            <button class="btn" type="submit" :disabled="saving">保存</button>
          </div>
        </form>

        <form v-if="billingEdit" class="inset-form" @submit.prevent="saveBilling">
          <div class="grid2">
            <div>
              <label>计费模式</label>
              <select v-model="billingForm.billing_mode">
                <option value="prepaid">预付</option>
                <option value="postpay">后付费</option>
              </select>
            </div>
            <div>
              <label>宽限天数（可空，空则用全局）</label>
              <input v-model="billingForm.grace_days" type="number" min="0" placeholder="默认全局" />
            </div>
            <div>
              <label>失败调用</label>
              <select v-model="billingForm.fail_charge_policy">
                <option value="waive">全额免计费，释放预冻结</option>
                <option value="input_only">只收输入 Token，输出不计</option>
              </select>
            </div>
          </div>
          <p class="muted tiny" style="margin-top:10px;">成功调用仍按实际用量多退少补。失败策略只影响非 2xx：默认不计费；只收输入时，预冻结里多出来的额度会退回。</p>
          <div class="actions" style="margin-top: 14px;">
            <button class="btn secondary" type="button" @click="billingEdit = false">取消</button>
            <button class="btn" type="submit" :disabled="saving">保存计费</button>
          </div>
        </form>
      </template>

      <template #cell-status="{ row: item }">
        <span class="badge" :class="statusClass(item)">{{ statusLabel(item) }}</span>
      </template>
      <template #cell-grace="{ row: item }">
        <span class="muted tiny">{{ formatUntil(item.grace_until) }}</span>
      </template>
      <template #cell-billing="{ row: item }">
        <span class="muted">{{ modeLabel(item.billing_mode) }}{{ item.grace_days != null ? ' · ' + item.grace_days + ' 天' : '' }} · {{ failLabel(item.fail_charge_policy) }}</span>
      </template>
      <template #cell-cycle="{ row: item }">
        <span class="muted">
          {{ cycleLabel(item.billing_cycle) }} · {{ windowLabel(item.metering_window) }} ·
          <span class="ccy-inline">
            <FlagMark :code="currencyMeta(item.settlement_currency).flag" />
            {{ currencyMeta(item.settlement_currency).value }}
          </span>
        </span>
      </template>
      <template #cell-actions="{ row: item }">
        <button v-if="canWrite" class="btn link" type="button" @click="startEdit(item)">编辑</button>
        <button v-if="canBilling" class="btn link" type="button" @click="startBilling(item)">计费模式</button>
        <button v-if="canWrite && admitted(item)" class="btn link" type="button" @click="suspend(item)">停用</button>
        <button v-if="canWrite && !admitted(item)" class="btn link" type="button" @click="unsuspend(item)">解除停用</button>
      </template>
    </DataTable>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api'
import { hasCap, session } from '../auth'
import SearchSelect from '../components/SearchSelect.vue'
import FlagMark from '../components/FlagMark.vue'
import CsvExportButton from '../components/CsvExportButton.vue'
import DataTable from '../components/DataTable.vue'
import { usePagedList } from '../composables/usePagedList'
import { dateTimeText } from '../export-range'
import { CURRENCY_OPTIONS, currencyMeta } from '../currency-options'
import { BILLING_CYCLES, METERING_WINDOWS, cycleHint, cycleLabel, windowHint, windowLabel } from '../billing-cycle'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { ask: askConfirm } = useConfirm()
const toast = useToast()

const currencyOptions = CURRENCY_OPTIONS
const billingCycles = BILLING_CYCLES
const meteringWindows = METERING_WINDOWS

// server-paged list; sortable keys are the backend whitelist (id, name, status, created_at)
const list = usePagedList((params) => api.listTenants(params))
// /tenants?q=<name> (the Ctrl+K quick search) opens the list already searched
const route = useRoute()
const queryText = () => (typeof route?.query?.q === 'string' ? route.query.q.trim() : '')
watch(() => route?.query?.q, () => {
  if (list.loaded) list.search(queryText())
})
const editing = ref(false)
const billingEdit = ref(false)
const saving = ref(false)
const canWrite = computed(() => hasCap('tenant.write'))
const canBilling = computed(() => hasCap('tenant.billing.write'))
const canCreate = computed(() => canWrite.value && session.data_scope?.type !== 'tenant')
const columns = computed(() => [
  { key: 'name', title: '名称', sortable: true },
  { key: 'status', title: '状态', sortable: true },
  { key: 'grace', title: '宽限截止', optional: true },
  { key: 'billing', title: '计费', optional: true },
  { key: 'cycle', title: '出账 / 计量 / 币种', optional: true },
  ...(canWrite.value || canBilling.value ? [{ key: 'actions', title: '操作' }] : []),
])
const form = reactive({ id: null, name: '', billing_cycle: 'monthly', metering_window: 'hourly', settlement_currency: 'CNY' })
const billingForm = reactive({ id: null, billing_mode: 'prepaid', grace_days: '', fail_charge_policy: 'waive' })

function admitted(item) {
  return item.status === 'active' || item.status === 'grace_period'
}

function statusLabel(item) {
  if (item.status === 'grace_period') return '宽限'
  if (item.status === 'suspended' || item.status === 'disabled') {
    return item.status_reason === 'arrears' ? '欠费停用' : '停用'
  }
  if (item.status === 'data_retention' || item.status === 'archived') return item.status
  return '启用'
}

function statusClass(item) {
  if (item.status === 'active') return 'on'
  if (item.status === 'grace_period') return 'warn'
  return 'off'
}

function modeLabel(m) {
  return m === 'postpay' ? '后付费' : '预付'
}

function failLabel(policy) {
  return policy === 'input_only' ? '失败只收输入' : '失败免计费'
}

const exportColumns = [
  { title: 'ID', key: 'id' },
  { title: '名称', key: 'name' },
  { title: '状态', get: (r) => statusLabel(r) },
  { title: '宽限截止', get: (r) => (r.grace_until ? formatUntil(r.grace_until) : '') },
  { title: '计费模式', get: (r) => modeLabel(r.billing_mode) },
  { title: '宽限天数', key: 'grace_days' },
  { title: '失败调用', get: (r) => failLabel(r.fail_charge_policy) },
  { title: '出账周期', get: (r) => cycleLabel(r.billing_cycle) },
  { title: '计量窗口', get: (r) => windowLabel(r.metering_window) },
  { title: '币种', get: (r) => currencyMeta(r.settlement_currency).value },
  { title: '创建时间', get: (r) => dateTimeText(r.created_at) },
]

function exportFilters(win) {
  const query = { ...list.params }
  delete query.page
  delete query.page_size
  if (win.from) query.from = win.from
  if (win.to) query.to = win.to
  return query
}

function formatUntil(v) {
  if (!v) return '—'
  const d = new Date(v)
  if (Number.isNaN(d.getTime())) return v
  return d.toLocaleString()
}

function startCreate() {
  billingEdit.value = false
  Object.assign(form, { id: null, name: '', billing_cycle: 'monthly', metering_window: 'hourly', settlement_currency: 'CNY' })
  editing.value = true
}

function startEdit(item) {
  billingEdit.value = false
  Object.assign(form, {
    id: item.id,
    name: item.name,
    billing_cycle: item.billing_cycle || 'monthly',
    metering_window: item.metering_window || 'hourly',
    settlement_currency: item.settlement_currency || 'CNY',
  })
  editing.value = true
}

function startBilling(item) {
  editing.value = false
  Object.assign(billingForm, {
    id: item.id,
    billing_mode: item.billing_mode || 'prepaid',
    grace_days: item.grace_days == null ? '' : String(item.grace_days),
    fail_charge_policy: item.fail_charge_policy || 'waive',
  })
  billingEdit.value = true
}

async function save() {
  saving.value = true
  try {
    const body = {
      name: form.name,
      billing_cycle: form.billing_cycle,
      metering_window: form.metering_window,
      settlement_currency: String(form.settlement_currency || 'CNY').trim().toUpperCase(),
    }
    if (form.id) await api.updateTenant(form.id, body)
    else await api.createTenant(body)
    editing.value = false
    toast.success('已保存')
    await list.reload()
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}

async function saveBilling() {
  saving.value = true
  try {
    const body = { billing_mode: billingForm.billing_mode, fail_charge_policy: billingForm.fail_charge_policy || 'waive' }
    if (billingForm.grace_days !== '') body.grace_days = Number(billingForm.grace_days)
    else body.grace_days = null
    await api.updateTenantBilling(billingForm.id, body)
    billingEdit.value = false
    toast.success('计费模式已更新')
    await list.reload()
  } catch (e) {
    toast.error(e)
  } finally {
    saving.value = false
  }
}

async function suspend(item) {
  const ok = await askConfirm({
    level: 'caution',
    title: '停用租户',
    message: `停用租户 #${item.id}「${item.name}」。`,
    impact: ['其下 Key 立即不可用', '可以在租户列表里解除停用'],
    confirmText: '确认停用',
  })
  if (!ok) return
  try {
    await api.suspendTenant(item.id)
    toast.success('已停用')
    await list.reload()
  } catch (e) {
    toast.error(e)
  }
}

async function unsuspend(item) {
  const arrears = item.status_reason === 'arrears'
  const ok = await askConfirm({
    level: 'caution',
    title: '解除租户停用',
    message: `解除停用租户 #${item.id}「${item.name}」。`,
    impact: arrears
      ? ['该租户因欠费停用', '解除后若账单仍逾期，出账任务会再次停用']
      : ['解除后租户恢复为正常状态'],
    confirmText: '确认解除',
  })
  if (!ok) return
  try {
    await api.unsuspendTenant(item.id)
    toast.success('已解除停用')
    await list.reload()
  } catch (e) {
    toast.error(e)
  }
}

onMounted(() => {
  list.q = queryText()
  return list.load()
})
</script>
