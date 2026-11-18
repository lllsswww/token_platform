<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <p class="muted tiny">对账差异只开单，不自动关单；关单前会重新对账，勾稽一致才可关闭。</p>
    <DataTable
      :columns="columns"
      v-bind="list.bind"
      row-key="ticket_no"
      search-placeholder="搜索工单号、账单号或租户"
      empty-text="没有对账工单。"
      @page="list.goPage"
      @sort="list.sortBy"
      @search="list.search"
      @retry="list.reload"
    >
      <template #toolbar>
        <label class="inline-filter">
          状态
          <select v-model="list.filters.status" data-filter-status @change="list.refilter()">
            <option value="">全部</option>
            <option value="open">未关闭</option>
            <option value="closed">已关闭</option>
          </select>
        </label>
        <label class="inline-filter">
          账单号
          <input v-model="billNo" placeholder="BILL-…" data-filter-bill @keyup.enter="applyBill" />
        </label>
        <button class="btn secondary btn-sm" type="button" data-filter-apply @click="applyBill">查询</button>
        <CsvExportButton filename="对账工单" :columns="exportColumns" :rows="list.items" :fetch-page="list.fetchRange" async-kind="recon_ticket" :export-filters="exportFilters" />
      </template>

      <template #cell-ticket_no="{ row }">
        <span class="mono tiny">{{ row.ticket_no }}</span>
      </template>
      <template #cell-bill_no="{ row }">
        <span class="mono tiny">
          <router-link class="usage-link" to="/billing-details?section=bills">{{ row.bill_no }}</router-link>
        </span>
      </template>
      <template #cell-tenant="{ row }">{{ row.tenant_name || ('#' + row.tenant_id) }}</template>
      <template #cell-amount_gap="{ row }"><span class="money">{{ formatMoney(row.amount_gap) }}</span></template>
      <template #cell-token_gap="{ row }"><span class="mono">{{ row.token_gap }}</span></template>
      <template #cell-funds_gap="{ row }"><span class="money">{{ formatMoney(row.funds_gap) }}</span></template>
      <template #cell-status="{ row }">
        <span class="badge" :class="row.status === 'open' ? 'danger-badge' : 'on'">
          {{ row.status === 'open' ? '未关闭' : '已关闭' }}
        </span>
      </template>
      <template #cell-actions="{ row }">
        <Can cap="bill.write">
          <button
            v-if="row.status === 'open'"
            class="btn btn-sm"
            type="button"
            :disabled="busy === row.ticket_no"
            @click="close(row)"
          >
            关闭
          </button>
        </Can>
      </template>
    </DataTable>
  </section>
</template>

<script setup>
import { onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api'
import Can from '../components/Can.vue'
import CsvExportButton from '../components/CsvExportButton.vue'
import DataTable from '../components/DataTable.vue'
import { usePagedList } from '../composables/usePagedList'
import { dateTimeText } from '../export-range'

const columns = [
  { key: 'ticket_no', title: '工单', sortable: true },
  { key: 'bill_no', title: '账单', sortable: true },
  { key: 'tenant', title: '租户', sortable: true },
  { key: 'amount_gap', title: '金额差', align: 'num' },
  { key: 'token_gap', title: 'token 差', align: 'num', optional: true },
  { key: 'funds_gap', title: '资金差', align: 'num', optional: true },
  { key: 'status', title: '状态', sortable: true },
  { key: 'actions', title: '' },
]

const exportColumns = [
  { title: '工单', key: 'ticket_no' },
  { title: '账单', key: 'bill_no' },
  { title: '租户', get: (r) => r.tenant_name || `#${r.tenant_id}` },
  { title: '金额差', key: 'amount_gap' },
  { title: 'token 差', key: 'token_gap' },
  { title: '资金差', key: 'funds_gap' },
  { title: '状态', get: (r) => (r.status === 'open' ? '未关闭' : '已关闭') },
  { title: '创建时间', get: (r) => dateTimeText(r.created_at) },
]

const route = useRoute()
const error = ref('')
const notice = ref('')
const busy = ref('')
const billNo = ref('')

// status and bill_no are server filters; q searches ticket, bill and tenant name
const list = usePagedList((params) => api.listReconTickets(params), {
  filters: { status: 'open', bill_no: '' },
  isFiltered: (f) => f.status !== 'open' || f.bill_no !== '',
})

function exportFilters(win) {
  const query = { ...list.params }
  delete query.page
  delete query.page_size
  if (win.from) query.from = win.from
  if (win.to) query.to = win.to
  return query
}

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return v || '0.0000'
}

function applyBill() {
  list.filters.bill_no = billNo.value.trim()
  return list.refilter()
}

async function close(row) {
  busy.value = row.ticket_no
  error.value = ''
  notice.value = ''
  try {
    await api.closeReconTicket(row.ticket_no, { reason: 'matched after re-recon' })
    notice.value = `已关闭 ${row.ticket_no}`
    await list.reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

watch(() => route.query.bill_no, (v) => {
  if (v) {
    billNo.value = String(v)
    list.filters.bill_no = String(v)
    list.filters.status = ''
  }
}, { immediate: true })

onMounted(() => list.load())
</script>
