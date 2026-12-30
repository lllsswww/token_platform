<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <table class="data">
      <thead>
        <tr><th>租户</th><th>主体</th><th>名称</th><th>核验</th><th>状态</th><th>材料</th><th v-if="canReview"></th></tr>
      </thead>
      <tbody>
        <tr v-for="row in items" :key="row.id">
          <td class="mono">#{{ row.tenant_id }}</td>
          <td>{{ row.subject === 'enterprise' ? '企业' : '个人' }}</td>
          <td>{{ row.company_name || row.id_type }}<div class="muted tiny mono">{{ row.id_number_mask }}</div></td>
          <td>
            {{ methodText(row.verify_method) }}
            <div v-if="row.payment" class="muted tiny">
              {{ row.payment.account_name }} · {{ row.payment.bank }} · {{ row.payment.account_no }}
              <div v-if="row.payment.expected_amount">打款金额 {{ row.payment.expected_amount }}</div>
              <button v-if="canReview && row.payment.status === 'awaiting_dispatch'" class="btn link" type="button" @click="dispatchPay(row)">标记已打款</button>
            </div>
          </td>
          <td>{{ statusText(row.status) }}</td>
          <td>
            <button v-if="row.license_object_key" class="btn link" type="button" @click="openDoc(row.license_object_key)">执照</button>
            <button v-if="row.auth_object_key" class="btn link" type="button" @click="openDoc(row.auth_object_key)">授权书</button>
          </td>
          <td v-if="canReview">
            <button v-if="open(row)" class="btn link" type="button" @click="review(row, 'approve')">通过</button>
            <button v-if="open(row)" class="btn link" type="button" @click="review(row, 'reject')">驳回</button>
          </td>
        </tr>
        <tr v-if="!items.length"><td colspan="7" class="muted">没有待审核材料</td></tr>
      </tbody>
    </table>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import { useConfirm } from '../composables/useConfirm'
import { useToast } from '../composables/useToast'

const { askText } = useConfirm()
const toast = useToast()
const items = ref([])
const error = ref('')
const canReview = computed(() => hasCap('kyc.review'))

function open(row) {
  return row.status === 'submitted' || row.status === 'reviewing' || row.status === 'pending_review'
}
function methodText(v) {
  if (v === 'manual') return '人工'
  if (v === 'corporate_payment') return '对公打款'
  if (v === 'face') return '人脸'
  return v || '—'
}
function statusText(v) {
  if (v === 'submitted') return '待审核'
  if (v === 'reviewing') return '审核中'
  if (v === 'verified') return '已通过'
  if (v === 'rejected') return '已驳回'
  return v || '—'
}

async function load() {
  const data = await api.getKYC()
  items.value = data.items || []
}

async function openDoc(key) {
  try {
    const res = await fetch('/api/v1/kyc/documents?key=' + encodeURIComponent(key), { credentials: 'include' })
    if (!res.ok) {
      const data = await res.json().catch(() => ({}))
      throw new Error(data.error || '材料无法打开')
    }
    const blob = await res.blob()
    window.open(URL.createObjectURL(blob))
  } catch (e) {
    toast.error(e)
  }
}

async function dispatchPay(row) {
  try {
    await api.dispatchKYCPayment(row.id)
    toast.success('已标记打款，客户可以回填金额')
    await load()
  } catch (e) {
    toast.error(e)
  }
}

async function review(row, decision) {
  const who = `租户 #${row.tenant_id}「${row.company_name || row.id_type || row.id}」`
  let reason = ''
  if (decision === 'reject') {
    // Cancelling the prompt (null) must not send the rejection at all.
    const text = await askText({
      title: '驳回实名材料',
      message: `${who}。原因会展示给客户，并写入审计。`,
      label: '驳回原因',
      required: true,
      minLength: 2,
      maxLength: 200,
      multiline: true,
      confirmText: '确认驳回',
    })
    if (text === null) return
    reason = text
  }
  try {
    await api.reviewKYC(row.id, { decision, reason })
    toast.success(decision === 'reject' ? '已驳回' : '已通过')
    await load()
  } catch (e) {
    toast.error(e)
  }
}

onMounted(async () => {
  try {
    await load()
  } catch (e) {
    error.value = e.message
  }
})
</script>
