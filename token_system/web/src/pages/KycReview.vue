<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <table class="data">
      <thead>
        <tr><th>租户</th><th>类型</th><th>掩码</th><th>状态</th><th v-if="canReview"></th></tr>
      </thead>
      <tbody>
        <tr v-for="row in items" :key="row.id">
          <td class="mono">#{{ row.tenant_id }}</td>
          <td>{{ row.id_type }}</td>
          <td class="mono">{{ row.id_number_mask }}</td>
          <td>{{ row.status }}</td>
          <td v-if="canReview">
            <button v-if="row.status === 'submitted' || row.status === 'pending_review'" class="btn link" type="button" @click="review(row, 'approve')">通过</button>
            <button v-if="row.status === 'submitted' || row.status === 'pending_review'" class="btn link" type="button" @click="review(row, 'reject')">驳回</button>
          </td>
        </tr>
        <tr v-if="!items.length"><td colspan="5" class="muted">没有待审核材料</td></tr>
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

async function load() {
  const data = await api.getKYC()
  items.value = data.items || []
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
