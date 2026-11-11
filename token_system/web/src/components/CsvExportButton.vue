<template>
  <button
    class="btn secondary btn-sm"
    type="button"
    :disabled="!rows.length"
    :title="rows.length ? `导出当前已加载的 ${rows.length} 行` : '没有可导出的数据'"
    @click="run"
  >导出 CSV</button>
</template>

<script setup>
import { downloadCSV } from '../csv-export'

// Exports exactly the rows the page holds now (the current filter and page).
const props = defineProps({
  filename: { type: String, required: true },
  columns: { type: Array, required: true },
  rows: { type: Array, default: () => [] },
})

function run() {
  downloadCSV(props.filename, props.columns, props.rows)
}
</script>
