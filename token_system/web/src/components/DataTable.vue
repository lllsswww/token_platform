<template>
  <div class="dt" data-dt :aria-busy="loading ? 'true' : 'false'">
    <div class="dt-toolbar toolbar">
      <slot name="toolbar" />
      <form v-if="searchable" class="dt-search" role="search" @submit.prevent="submitSearch">
        <input
          v-model="draft"
          type="search"
          class="dt-search-input"
          data-dt-search
          :placeholder="searchPlaceholder"
          :aria-label="searchPlaceholder"
          @input="scheduleSearch"
        />
        <button class="btn secondary btn-sm" type="submit" data-dt-search-go>搜索</button>
      </form>
      <details v-if="optionalColumns.length" class="dt-cols" data-dt-cols>
        <summary class="btn secondary btn-sm">列</summary>
        <div class="dt-cols-menu">
          <label v-for="c in optionalColumns" :key="c.key" class="check">
            <input type="checkbox" :checked="!hidden.has(c.key)" :data-dt-col-toggle="c.key" @change="toggleColumn(c.key)" />
            {{ c.title }}
          </label>
        </div>
      </details>
    </div>

    <slot name="above" />

    <div v-if="error" class="alert err dt-error" role="alert" data-dt-error>
      <span>{{ error }}</span>
      <button class="btn secondary btn-sm" type="button" data-dt-retry @click="$emit('retry')">重试</button>
    </div>

    <div v-if="!loaded && loading" class="skeleton dt-loading" data-dt-loading aria-hidden="true">
      <span v-for="n in 5" :key="n" class="skeleton-line" :style="{ width: 100 - ((n * 17) % 40) + '%' }"></span>
    </div>

    <div v-else-if="loaded || !error" class="table-wrap" :class="{ 'dt-busy': loading }">
      <table>
        <thead>
          <tr>
            <th
              v-for="c in shown"
              :key="c.key"
              :class="[c.align === 'num' ? 'num' : '', c.class]"
              :aria-sort="ariaSort(c)"
            >
              <button
                v-if="sortKeyOf(c)"
                type="button"
                class="dt-sort"
                :data-dt-sort="c.key"
                :disabled="loading"
                @click="$emit('sort', sortKeyOf(c))"
              >
                {{ c.title }}
                <span class="dt-sort-mark" aria-hidden="true">{{ sortMark(c) }}</span>
              </button>
              <template v-else>{{ c.title }}</template>
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="loaded && rows.length === 0" data-dt-empty>
            <td :colspan="shown.length || 1" class="muted">
              <slot name="empty" :filtered="filtered">{{ filtered ? '没有符合条件的记录。可以换个关键词，或清空搜索和筛选。' : emptyText }}</slot>
            </td>
          </tr>
          <tr v-for="(row, index) in rows" :key="keyOf(row, index)" data-dt-row>
            <td v-for="c in shown" :key="c.key" :class="[c.align === 'num' ? 'num' : '', c.cellClass]">
              <slot :name="'cell-' + c.key" :row="row" :value="valueOf(row, c)" :index="index">{{ valueOf(row, c) }}</slot>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-if="loaded && total > 0" class="pager dt-pager" data-dt-pager>
      <span class="muted">
        共 <span data-dt-total>{{ pager.total }}</span> 条 · 第 <span data-dt-page>{{ pager.page }}</span> / <span data-dt-pages>{{ pager.pages }}</span> 页
        <span class="tiny">（{{ pager.from }}–{{ pager.to }}）</span>
      </span>
      <div class="actions">
        <button class="btn secondary btn-sm" type="button" data-dt-prev :disabled="!pager.hasPrev || loading" @click="$emit('page', pager.page - 1)">上一页</button>
        <button class="btn secondary btn-sm" type="button" data-dt-next :disabled="!pager.hasNext || loading" @click="$emit('page', pager.page + 1)">下一页</button>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { DEFAULT_PAGE_SIZE, pagerState, sortKeyOf, visibleColumns } from '../paged-list'

// The one table of the server-paged lists (batch 3B): loading, empty and error
// states, a pager, header sorting, a search box and a column switch. It holds no
// data of its own; usePagedList (or any owner of these props) does.
//
// columns: [{ key, title, sortable, sortKey, optional, align: 'num', class, cellClass, get(row) }]
//   sortable   the header is a button; the server gets sortKey (default: key)
//   optional   the user can hide the column from the "列" menu
// slots: cell-<key> ({ row, value, index }), toolbar, above (between toolbar and
//   table, for inline forms), empty
// events: page(n), sort(key), search(text), retry
const props = defineProps({
  columns: { type: Array, required: true },
  rows: { type: Array, default: () => [] },
  total: { type: Number, default: 0 },
  page: { type: Number, default: 1 },
  pageSize: { type: Number, default: DEFAULT_PAGE_SIZE },
  sort: { type: String, default: '' },
  order: { type: String, default: '' },
  q: { type: String, default: '' },
  loading: { type: Boolean, default: false },
  loaded: { type: Boolean, default: false },
  error: { type: String, default: '' },
  filtered: { type: Boolean, default: false },
  rowKey: { type: [String, Function], default: 'id' },
  searchable: { type: Boolean, default: true },
  searchPlaceholder: { type: String, default: '搜索' },
  searchDelay: { type: Number, default: 350 },
  emptyText: { type: String, default: '没有数据' },
})
const emit = defineEmits(['page', 'sort', 'search', 'retry'])

const hidden = ref(new Set())
const draft = ref(props.q)
let timer = null

const shown = computed(() => visibleColumns(props.columns, hidden.value))
const optionalColumns = computed(() => props.columns.filter((c) => c.optional))
const pager = computed(() => pagerState({ page: props.page, total: props.total, pageSize: props.pageSize }))

watch(() => props.q, (value) => { draft.value = value })

function clearTimer() {
  if (timer !== null) {
    clearTimeout(timer)
    timer = null
  }
}

function submitSearch() {
  clearTimer()
  emit('search', draft.value)
}

// typing searches by itself after a pause; Enter and the button do not wait
function scheduleSearch() {
  clearTimer()
  timer = setTimeout(() => {
    timer = null
    emit('search', draft.value)
  }, props.searchDelay)
}

onBeforeUnmount(clearTimer)

function toggleColumn(key) {
  const next = new Set(hidden.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  hidden.value = next
}

function valueOf(row, column) {
  if (typeof column.get === 'function') return column.get(row)
  return row?.[column.key]
}

function keyOf(row, index) {
  if (typeof props.rowKey === 'function') return props.rowKey(row, index)
  const value = row?.[props.rowKey]
  return value === undefined || value === null ? index : value
}

function active(column) {
  return props.sort !== '' && props.sort === sortKeyOf(column)
}

function ariaSort(column) {
  if (!sortKeyOf(column)) return undefined
  if (!active(column)) return 'none'
  return props.order === 'desc' ? 'descending' : 'ascending'
}

function sortMark(column) {
  if (!active(column)) return ''
  return props.order === 'desc' ? '↓' : '↑'
}
</script>
