<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>
    <div class="toolbar">
      <label class="inline-filter">
        状态
        <select v-model="status" @change="reload">
          <option value="">全部</option>
          <option value="open">未关闭</option>
          <option value="closed">已关闭</option>
        </select>
      </label>
      <label class="inline-filter">
        账单号
        <input v-model="billNo" placeholder="BILL-…" @keyup.enter="reload" />
      </label>
      <button class="btn secondary btn-sm" type="button" @click="reload">查询</button>
      <CsvExportButton filename="对账工单" :columns="exportColumns" :rows="items" />
    </div>
    <p class="muted tiny">对账差异只开单，不自动关单；关单前会重新对账，勾稽一致才可关闭。</p>
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>工单</th>
            <th>账单</th>
            <th>租户</th>
            <th class="num">金额差</th>
            <th class="num">token 差</th>
            <th class="num">资金差</th>
            <th>状态</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!items.length">
            <td colspan="8" class="muted">没有对账工单。</td>
          </tr>
          <tr v-for="row in items" :key="row.ticket_no">
            <td class="mono tiny">{{ row.ticket_no }}</td>
            <td class="mono tiny">
              <router-link class="usage-link" to="/billing-details?section=bills">{{ row.bill_no }}</router-link>
            </td>
            <td>{{ row.tenant_name || ('#' + row.tenant_id) }}</td>
            <td class="num money">{{ formatMoney(row.amount_gap) }}</td>
            <td class="num mono">{{ row.token_gap }}</td>
            <td class="num money">{{ formatMoney(row.funds_gap) }}</td>
            <td>
              <span class="badge" :class="row.status === 'open' ? 'danger-badge' : 'on'">
                {{ row.status === 'open' ? '未关闭' : '已关闭' }}
              </span>
            </td>
            <td>
              <Can cap="bill.write">
                <button
                  v-if="row.status === 'open'"
                  class="btn btn-sm"
                  type="button"
                  :disabled="busy === row.ticket_no"
                  @click="close(row)"
                >关闭</button>
              </Can>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api'
import Can from '../components/Can.vue'
import CsvExportButton from '../components/CsvExportButton.vue'

const exportColumns = [
  { title: '工单', key: 'ticket_no' },
  { title: '账单', key: 'bill_no' },
  { title: '租户', get: (r) => r.tenant_name || `#${r.tenant_id}` },
  { title: '金额差', key: 'amount_gap' },
  { title: 'token 差', key: 'token_gap' },
  { title: '资金差', key: 'funds_gap' },
  { title: '状态', get: (r) => (r.status === 'open' ? '未关闭' : '已关闭') },
]

const route = useRoute()
const items = ref([])
const error = ref('')
const notice = ref('')
const busy = ref('')
const status = ref('open')
const billNo = ref('')

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return v || '0.0000'
}

async function reload() {
  error.value = ''
  try {
    const q = new URLSearchParams({ page_size: '50' })
    if (status.value) q.set('status', status.value)
    if (billNo.value.trim()) q.set('bill_no', billNo.value.trim())
    const data = await api.listReconTickets(q.toString())
    items.value = data.items || []
  } catch (e) {
    error.value = e.message
  }
}

async function close(row) {
  busy.value = row.ticket_no
  error.value = ''
  notice.value = ''
  try {
    await api.closeReconTicket(row.ticket_no, { reason: 'matched after re-recon' })
    notice.value = `已关闭 ${row.ticket_no}`
    await reload()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}

watch(() => route.query.bill_no, (v) => {
  if (v) {
    billNo.value = String(v)
    status.value = ''
  }
}, { immediate: true })

onMounted(reload)
</script>
