<template>
  <section class="card">
    <div v-if="error" class="alert err" role="alert">{{ error }}</div>
    <div class="toolbar">
      <div class="kind-switch wrap" role="tablist" aria-label="价格范围">
        <button
          v-for="t in tabs"
          :key="t.value"
          type="button"
          role="tab"
          :aria-selected="kind === t.value"
          :class="{ 'is-on': kind === t.value }"
          @click="kind = t.value"
        >{{ t.label }} {{ counts[t.value] }}</button>
      </div>
      <label class="inline-filter grow">
        搜索
        <input v-model="keyword" placeholder="搜索名称或编码" autocomplete="off" />
      </label>
      <button class="btn secondary btn-sm" type="button" :disabled="loading" @click="load">刷新</button>
      <CsvExportButton filename="价格总览" :columns="exportColumns" :rows="shown" />
    </div>
    <p class="muted tiny">这里只列现在生效的价格：每个对象取已发布且已到生效时间的最新一版。商品价到「商品管理」里改，模型价到「映射」里改。</p>

    <p v-if="loading" class="muted">正在读取价格…</p>
    <div v-else class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>类型</th>
            <th>名称 / 编码</th>
            <th>币种</th>
            <th class="num">价格</th>
            <th>计费单位</th>
            <th>版本</th>
            <th>生效时间</th>
            <th>失效时间</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!shown.length">
            <td colspan="8" class="muted">没有符合条件的价格。</td>
          </tr>
          <tr v-for="row in shown" :key="row.id">
            <td><span class="badge" :class="row.kind === 'sku' ? 'tone-available' : ''">{{ row.kind === 'sku' ? '商品' : '模型' }}</span></td>
            <td>
              <div>{{ row.title }}</div>
              <div v-if="row.title !== row.code" class="muted tiny mono">{{ row.code }}</div>
            </td>
            <td>{{ row.currency }}</td>
            <td class="num mono">{{ row.priceText }}</td>
            <td class="tiny">{{ row.unit }}</td>
            <td>v{{ row.version }}</td>
            <td class="tiny">{{ row.from }}</td>
            <td class="tiny">{{ row.to || '—' }}</td>
            <td>
              <router-link v-if="row.kind === 'sku'" class="usage-link" :to="{ path: '/catalog', query: { pricing: row.code } }">定价</router-link>
              <router-link v-else class="usage-link" to="/routes">去映射</router-link>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import { billUnitLabel } from '../bill-unit'
import CsvExportButton from '../components/CsvExportButton.vue'
import { describeError } from '../error-codes'
import { priceOverviewRows } from '../sku-pricing'

// Price overview (console): what a customer is charged right now, models and
// products together. Read-only; edits live where each price belongs.
const items = ref([])
const skuNames = ref({})
const loading = ref(true)
const error = ref('')
const kind = ref('all')
const keyword = ref('')

const tabs = [
  { value: 'all', label: '全部' },
  { value: 'sku', label: '商品价' },
  { value: 'model', label: '模型价' },
]

const rows = computed(() => priceOverviewRows(items.value, skuNames.value, billUnitLabel))
const counts = computed(() => ({
  all: rows.value.length,
  sku: rows.value.filter((r) => r.kind === 'sku').length,
  model: rows.value.filter((r) => r.kind === 'model').length,
}))
const shown = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  return rows.value.filter((r) => {
    if (kind.value !== 'all' && r.kind !== kind.value) return false
    return !q || r.title.toLowerCase().includes(q) || r.code.toLowerCase().includes(q)
  })
})

const exportColumns = [
  { title: '类型', get: (r) => (r.kind === 'sku' ? '商品' : '模型') },
  { title: '名称', key: 'title' },
  { title: '编码', key: 'code' },
  { title: '币种', key: 'currency' },
  { title: '价格', key: 'priceText' },
  { title: '计费单位', key: 'unit' },
  { title: '版本', key: 'version' },
  { title: '生效时间', key: 'from' },
  { title: '失效时间', key: 'to' },
]

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await api.effectivePrices()
    items.value = res?.items || []
  } catch (e) {
    error.value = describeError(e, '读取价格失败').message || e.message
  } finally {
    loading.value = false
  }
  // names are a nicety: without them the SKU code is shown
  if (hasCap('sku.read')) {
    try {
      const res = await api.listSKUs()
      const map = {}
      for (const s of res?.items || []) map[s.sku_code] = s
      skuNames.value = map
    } catch {
      skuNames.value = {}
    }
  }
}

onMounted(load)
</script>
