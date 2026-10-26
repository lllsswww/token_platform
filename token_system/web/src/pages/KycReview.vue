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
          <td>{{ methodText(row.verify_method) }}</td>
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
  error.value = ''
  try {
    const res = await fetch('/api/v1/kyc/documents?key=' + encodeURIComponent(key), { credentials: 'include' })
    if (!res.ok) {
      const data = await res.json().catch(() => ({}))
      throw new Error(data.error || '材料无法打开')
    }
    const blob = await res.blob()
    window.open(URL.createObjectURL(blob))
  } catch (e) {
    error.value = e.message
  }
}

async function review(row, decision) {
  const reason = decision === 'reject' ? (window.prompt('驳回原因') || 'rejected') : ''
  try {
    await api.reviewKYC(row.id, { decision, reason })
    await load()
  } catch (e) {
    error.value = e.message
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
