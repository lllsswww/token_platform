<template>
  <SearchSelect
    remote
    :model-value="modelValue"
    :options="options"
    :selected-option="selectedOption"
    :placeholder="placeholder"
    :search-placeholder="searchPlaceholder"
    :empty-text="emptyText"
    :more-text="moreText"
    :disabled="disabled"
    :required="required"
    :clearable="clearable"
    :empty-label="emptyLabel"
    :empty-value="emptyValue"
    :number="number"
    :compact="compact"
    @search="onSearch"
    @update:model-value="onUpdate"
    @change="emit('change', $event)"
  />
</template>

<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import SearchSelect from './SearchSelect.vue'
import { api } from '../api'
import { hasCap } from '../auth'
import { tenantOptions } from '../select-options'

// One page of matches. The server already caps page_size at 100; 20 is enough
// to pick from, and a larger page would start looking like the old full list.
const PAGE_SIZE = 20
const DEBOUNCE_MS = 250

const props = defineProps({
  modelValue: { type: [String, Number], default: '' },
  // Optional rows the parent already has (a table lookup, not the menu).
  // They can label the current value. They are never listed when the box is empty.
  tenants: { type: Array, default: () => [] },
  placeholder: { type: String, default: '选择租户' },
  searchPlaceholder: { type: String, default: '搜索租户名称或编号' },
  disabled: Boolean,
  required: Boolean,
  clearable: Boolean,
  emptyLabel: { type: String, default: '全部租户' },
  emptyValue: { type: [String, Number], default: undefined },
  number: Boolean,
  compact: Boolean,
  showStatus: Boolean,
})

const emit = defineEmits(['update:modelValue', 'change'])

const query = ref('')
const hits = ref([])
const total = ref(0)
const loading = ref(false)
const failed = ref('')
const picked = ref(null)
let timer = 0
let searchSeq = 0
let labelSeq = 0

function blank(id) {
  return id == null || id === '' || Number(id) === 0
}

function optionOf(row) {
  return tenantOptions([row], { showStatus: props.showStatus })[0]
}

const fromProp = computed(() => {
  if (blank(props.modelValue)) return null
  const row = (props.tenants || []).find((t) => String(t.id) === String(props.modelValue))
  return row ? optionOf(row) : null
})

// The closed control needs a label even when the menu is empty.
const selectedOption = computed(() => {
  if (fromProp.value) return fromProp.value
  if (picked.value && String(picked.value.value) === String(props.modelValue)) return picked.value
  if (blank(props.modelValue)) return null
  const id = props.number ? Number(props.modelValue) : props.modelValue
  return { value: id, label: `租户 #${props.modelValue}` }
})

// An empty keyword lists nothing. Matches come only from the latest search.
const options = computed(() => (query.value ? tenantOptions(hits.value, { showStatus: props.showStatus }) : []))

const emptyText = computed(() => {
  if (!query.value) return '输入名称或编号查找'
  if (loading.value) return '正在查找…'
  if (failed.value) return failed.value
  return '无匹配项'
})

const moreText = computed(() => {
  if (!query.value || loading.value || failed.value) return ''
  const extra = total.value - hits.value.length
  return extra > 0 ? `还有 ${extra} 个，请缩小关键字` : ''
})

function onSearch(q) {
  query.value = q
  window.clearTimeout(timer)
  searchSeq += 1
  if (!q) {
    hits.value = []
    total.value = 0
    loading.value = false
    failed.value = ''
    return
  }
  loading.value = true
  failed.value = ''
  const mine = searchSeq
  timer = window.setTimeout(() => runSearch(q, mine), DEBOUNCE_MS)
}

async function runSearch(q, mine) {
  try {
    const data = await api.listTenants({ page: 1, page_size: PAGE_SIZE, q })
    if (mine !== searchSeq) return
    hits.value = data?.items || []
    total.value = Number(data?.total) || hits.value.length
    failed.value = ''
  } catch (e) {
    if (mine !== searchSeq || e?.aborted) return
    hits.value = []
    total.value = 0
    failed.value = e.message || '查找失败'
  } finally {
    if (mine === searchSeq) loading.value = false
  }
}

function remember(id) {
  const row = hits.value.find((t) => String(t.id) === String(id))
  if (row) picked.value = optionOf(row)
}

function onUpdate(v) {
  remember(v)
  emit('update:modelValue', v)
}

// A value chosen somewhere else (an edit form, the session) still needs a name.
// Ask by id. A blank value, or a name the parent already supplied, asks nothing.
watch(() => [props.modelValue, props.tenants], () => {
  const id = props.modelValue
  if (blank(id) || fromProp.value) return
  if (picked.value && String(picked.value.value) === String(id)) return
  if (!hasCap('tenant.read')) return
  const mine = ++labelSeq
  resolveLabel(id, mine)
}, { immediate: true })

async function resolveLabel(id, mine) {
  try {
    const data = await api.listTenants({ page: 1, page_size: PAGE_SIZE, q: String(id) })
    if (mine !== labelSeq || String(props.modelValue) !== String(id)) return
    const row = (data?.items || []).find((t) => String(t.id) === String(id))
    if (row) picked.value = optionOf(row)
  } catch (e) {
    if (e?.aborted) return
  }
}

onBeforeUnmount(() => window.clearTimeout(timer))
</script>
