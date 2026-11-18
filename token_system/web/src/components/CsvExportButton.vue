<template>
  <button
    v-if="!fetchPage && !asyncKind"
    class="btn secondary btn-sm"
    type="button"
    :disabled="!rows.length"
    :title="rows.length ? `导出当前已加载的 ${rows.length} 行` : '没有可导出的数据'"
    @click="exportLoaded"
  >导出 CSV</button>

  <span v-else ref="root" class="csv-export" data-csv-export>
    <button
      class="btn secondary btn-sm"
      type="button"
      aria-haspopup="dialog"
      :aria-expanded="open"
      data-csv-open
      @click="toggle"
    >导出 CSV</button>

    <div v-if="open" class="csv-panel" role="dialog" aria-label="导出 CSV" data-csv-panel @keydown.esc.stop="close">
      <p class="csv-title">按{{ dateLabel }}导出</p>
      <div class="csv-dates">
        <label>
          开始日期
          <input v-model="range.from" type="date" :max="range.to || undefined" :disabled="busy" aria-label="开始日期" data-csv-from @keydown.enter.prevent="exportRange" />
        </label>
        <label>
          结束日期
          <input v-model="range.to" type="date" :min="range.from || undefined" :disabled="busy" aria-label="结束日期" data-csv-to @keydown.enter.prevent="exportRange" />
        </label>
      </div>
      <div class="csv-presets" role="group" aria-label="常用区间">
        <button v-for="p in PRESETS" :key="p.key" class="btn link btn-sm" type="button" :disabled="busy" :data-csv-preset="p.key" @click="pick(p.key)">{{ p.label }}</button>
      </div>
      <p class="muted tiny" data-csv-hint>{{ hintText }}</p>

      <p v-if="problem" class="danger-text tiny" role="alert" data-csv-problem>{{ problem }}</p>
      <p v-if="progress" class="muted tiny" role="status" data-csv-progress>{{ progress }}</p>
      <div v-if="error" class="alert err" role="alert" data-csv-error>{{ error }}</div>
      <p v-if="notice" class="tiny" :class="warn ? 'danger-text' : 'muted'" role="status" data-csv-notice>{{ notice }}</p>

      <div class="csv-actions">
        <button class="btn btn-sm" type="button" :disabled="busy || !!problem" data-csv-run @click="exportRange">
          {{ busy ? '导出中…' : (hasRange ? '导出所选区间' : '导出全部') }}
        </button>
        <button v-if="busy" class="btn secondary btn-sm" type="button" data-csv-cancel @click="cancel">取消</button>
        <button v-if="rows.length" class="btn secondary btn-sm" type="button" :disabled="busy" :title="`只导出屏幕上这 ${rows.length} 行`" data-csv-page @click="exportLoaded">
          仅导出当前页（{{ rows.length }} 行）
        </button>
        <button class="btn secondary btn-sm" type="button" data-csv-close @click="close">关闭</button>
      </div>
    </div>
  </span>
</template>

<script setup>
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { downloadCSV } from '../csv-export'
import { describeError } from '../error-codes'
import {
  MAX_EXPORT_ROWS, collectPages, exportBaseName, hasRange as rangeIsSet, presetRange, rangeProblem, rangeQuery,
} from '../export-range'

// The server refuses a file bigger than this. It matches exportMaxRows in Go.
const EXPORT_SERVER_MAX = 100000
const EXPORT_POLL_MS = 800
const EXPORT_POLL_LIMIT_MS = 180000

// Two ways to use it:
//
//  - without `fetchPage`: one button that exports exactly the rows the page
//    holds now (the current filter and page), as before.
//  - with `fetchPage`: the button opens a small panel with a start and an end
//    date. "Export" then walks the list endpoint page by page for that window
//    (`fetchPage({ page, pageSize, from, to })` -> `{ items, total }`, from and
//    to are RFC 3339 and half open), so the file holds every row of the window
//    under the page's current search and filters, not just the page on screen.
//    "仅导出当前页" is still there for the rows on screen.
//  - with `asyncKind`: "导出全部 / 区间" asks the server to build the whole file
//    (POST /exports, then poll, then download). The current page is still the
//    rows on screen. Pages that are not one of the six full-list kinds omit
//    asyncKind and keep walking fetchPage in the browser.
const props = defineProps({
  filename: { type: String, required: true },
  columns: { type: Array, required: true },
  rows: { type: Array, default: () => [] },
  fetchPage: { type: Function, default: null },
  dateLabel: { type: String, default: '创建时间' },
  maxRows: { type: Number, default: MAX_EXPORT_ROWS },
  asyncKind: { type: String, default: '' },
  exportFilters: { type: Function, default: null },
})

const PRESETS = [
  { key: 'today', label: '今天' },
  { key: '7d', label: '近 7 天' },
  { key: '30d', label: '近 30 天' },
  { key: 'month', label: '本月' },
  { key: 'clear', label: '清除' },
]

const root = ref(null)
const open = ref(false)
const busy = ref(false)
const range = reactive({ from: '', to: '' })
const progress = ref('')
const error = ref('')
const notice = ref('')
const warn = ref(false)
let cancelled = false

const problem = computed(() => rangeProblem(range))
const hasRange = computed(() => rangeIsSet(range))
const hintText = computed(() => {
  const dates = '含开始日和结束日整天（按本机时间）。'
  if (props.asyncKind) {
    return `${dates}两个日期都不选，则按当前筛选由服务器生成全部匹配行。一次最多 ${EXPORT_SERVER_MAX.toLocaleString()} 行。`
  }
  return `${dates}两个日期都不选，则导出符合当前筛选的全部记录。一次最多 ${props.maxRows.toLocaleString()} 行。`
})

function resetMessages() {
  progress.value = ''
  error.value = ''
  notice.value = ''
  warn.value = false
}

function exportLoaded() {
  downloadCSV(props.filename, props.columns, props.rows)
}

function toggle() {
  if (open.value) close()
  else {
    resetMessages()
    open.value = true
  }
}

function close() {
  if (busy.value) return // a running export keeps its panel so it can be cancelled
  open.value = false
}

function pick(key) {
  const next = presetRange(key)
  range.from = next.from
  range.to = next.to
  resetMessages()
}

function cancel() {
  cancelled = true
}

function wait(ms) {
  return new Promise((resolve) => { setTimeout(resolve, ms) })
}

async function exportAsync() {
  resetMessages()
  cancelled = false
  busy.value = true
  try {
    const win = rangeQuery(range)
    const filters = typeof props.exportFilters === 'function' ? props.exportFilters(win) : { ...win }
    let task = await api.createExport({ kind: props.asyncKind, filters: filters || {} })
    const started = Date.now()
    while (task.status === 'pending' || task.status === 'running') {
      if (cancelled) {
        notice.value = '已停止等待。任务仍在生成，再次导出会下载同一份文件。'
        return
      }
      if (Date.now() - started > EXPORT_POLL_LIMIT_MS) {
        notice.value = `任务 ${task.id} 仍在生成，请稍后再点导出。`
        return
      }
      progress.value = '正在服务器上生成全量 CSV…'
      await wait(EXPORT_POLL_MS)
      if (cancelled) {
        notice.value = '已停止等待。任务仍在生成，再次导出会下载同一份文件。'
        return
      }
      task = await api.getExport(task.id)
    }
    if (task.status !== 'succeeded') {
      const d = describeError({ message: task.error || '', code: task.error_code || '' }, '导出失败')
      error.value = d.hint ? `${d.message} ${d.hint}` : d.message
      return
    }
    await api.downloadExport(task.id)
    notice.value = `已导出 ${Number(task.row_count || 0).toLocaleString()} 行。`
  } catch (e) {
    if (e?.aborted === true || e?.cancelled === true) return
    const d = describeError(e, '导出失败')
    if (d.cancelled) return
    error.value = d.hint ? `${d.message} ${d.hint}` : d.message
  } finally {
    busy.value = false
    progress.value = ''
  }
}

async function exportRange() {
  if (busy.value || problem.value) return
  if (props.asyncKind) {
    await exportAsync()
    return
  }
  if (!props.fetchPage) return
  resetMessages()
  cancelled = false
  busy.value = true
  try {
    const out = await collectPages(props.fetchPage, {
      range: { from: range.from, to: range.to },
      max: props.maxRows,
      isCancelled: () => cancelled,
      onProgress: ({ loaded, total }) => {
        progress.value = `已读取 ${loaded.toLocaleString()} / ${total.toLocaleString()} 行…`
      },
    })
    if (out.cancelled) {
      notice.value = '已取消，没有生成文件。'
      return
    }
    if (!out.rows.length) {
      notice.value = hasRange.value ? '这个日期区间没有数据，没有生成文件。' : '没有可导出的数据。'
      return
    }
    downloadCSV(exportBaseName(props.filename, range), props.columns, out.rows)
    if (out.truncated) {
      warn.value = true
      notice.value = `符合条件的共 ${out.total.toLocaleString()} 行，只导出了前 ${out.rows.length.toLocaleString()} 行。请缩小日期区间，分几次导出。`
    } else {
      notice.value = `已导出 ${out.rows.length.toLocaleString()} 行。`
    }
  } catch (e) {
    if (e?.aborted === true) return // the route changed under the export
    error.value = e?.message || '导出失败'
  } finally {
    busy.value = false
    progress.value = ''
  }
}

function onPointerDown(ev) {
  if (!open.value || busy.value) return
  if (root.value && !root.value.contains(ev.target)) open.value = false
}

watch(open, (isOpen) => {
  if (isOpen) document.addEventListener('pointerdown', onPointerDown)
  else document.removeEventListener('pointerdown', onPointerDown)
})

onBeforeUnmount(() => {
  cancelled = true
  document.removeEventListener('pointerdown', onPointerDown)
})
</script>
