<template>
  <div
    ref="rootEl"
    class="search-select"
    :class="{ 'is-open': open, 'is-disabled': disabled, 'is-compact': compact }"
  >
    <input
      v-if="allowCustom"
      ref="triggerEl"
      class="search-select-input"
      :value="open ? query : displayLabel"
      :placeholder="placeholder"
      :disabled="disabled"
      :required="required"
      autocomplete="off"
      role="combobox"
      aria-autocomplete="list"
      :aria-expanded="open"
      :aria-controls="listId"
      @focus="openPanel"
      @input="onCustomInput"
      @keydown="onKey"
    />
    <button
      v-else
      ref="triggerEl"
      type="button"
      class="search-select-trigger"
      :disabled="disabled"
      role="combobox"
      :aria-expanded="open"
      :aria-controls="listId"
      @click="toggle"
      @keydown="onKey"
    >
      <span v-if="selected" class="search-select-value">
        <PspMark v-if="selected.icon" :code="selected.icon" />
        <FlagMark v-else-if="selected.flag" :code="selected.flag" />
        <VendorMark v-else-if="selected.vendor" :code="selected.vendor" />
        <span class="search-select-text">{{ selected.label }}</span>
        <span v-if="selected.hint" class="search-select-hint">{{ selected.hint }}</span>
      </span>
      <span v-else class="search-select-placeholder">{{ placeholder }}</span>
      <svg class="search-select-chevron" viewBox="0 0 16 16" aria-hidden="true">
        <path d="M4.2 6.2 8 10l3.8-3.8" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"/>
      </svg>
    </button>
    <input
      v-if="!allowCustom"
      class="search-select-req"
      tabindex="-1"
      aria-hidden="true"
      :value="isEmpty ? '' : '1'"
      :required="required"
      :disabled="disabled"
    />
    <Teleport to="body">
      <div
        v-if="open"
        class="search-select-menu"
        :style="menuStyle"
      >
        <input
          v-if="!allowCustom"
          ref="queryEl"
          v-model="query"
          class="search-select-query"
          :placeholder="searchPlaceholder"
          autocomplete="off"
          @keydown="onKey"
        />
        <ul :id="listId" class="search-select-list" role="listbox">
          <li
            v-if="clearable"
            class="search-select-option is-empty"
            :class="{ 'is-active': active === -1 }"
            role="option"
            @mouseenter="active = -1"
            @mousedown.prevent="pick(null)"
          >
            {{ emptyLabel }}
          </li>
          <li
            v-for="(opt, i) in filtered"
            :key="String(opt.value) + ':' + i"
            class="search-select-option"
            :class="{ 'is-active': active === i, 'is-selected': isSelected(opt), 'is-disabled': opt.disabled }"
            role="option"
            :aria-selected="isSelected(opt)"
            @mouseenter="active = i"
            @mousedown.prevent="pick(opt)"
          >
            <PspMark v-if="opt.icon" :code="opt.icon" />
            <FlagMark v-else-if="opt.flag" :code="opt.flag" />
            <VendorMark v-else-if="opt.vendor" :code="opt.vendor" />
            <span class="search-select-text">{{ opt.label }}</span>
            <span v-if="opt.hint" class="search-select-hint">{{ opt.hint }}</span>
          </li>
          <li v-if="!filtered.length" class="search-select-empty">{{ emptyText }}</li>
          <li v-if="filtered.length && moreText" class="search-select-empty">{{ moreText }}</li>
        </ul>
      </div>
    </Teleport>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import FlagMark from './FlagMark.vue'
import PspMark from './PspMark.vue'
import VendorMark from './VendorMark.vue'

let seq = 0

const props = defineProps({
  modelValue: { type: [String, Number], default: '' },
  options: { type: Array, default: () => [] },
  placeholder: { type: String, default: '请选择' },
  searchPlaceholder: { type: String, default: '搜索关键词' },
  disabled: Boolean,
  required: Boolean,
  clearable: Boolean,
  emptyLabel: { type: String, default: '全部' },
  emptyValue: { type: [String, Number], default: undefined },
  number: Boolean,
  allowCustom: Boolean,
  compact: Boolean,
  // Remote lists are already filtered by the parent. An empty query must not
  // fall back to showing every option the parent happens to know about.
  remote: Boolean,
  selectedOption: { type: Object, default: null },
  emptyText: { type: String, default: '无匹配项' },
  moreText: { type: String, default: '' },
})

const emit = defineEmits(['update:modelValue', 'change', 'search'])

const open = ref(false)
const query = ref('')
const active = ref(0)
const rootEl = ref(null)
const triggerEl = ref(null)
const queryEl = ref(null)
const menuStyle = ref({})
const listId = `ss-list-${++seq}`

const isNumber = computed(() => props.number || typeof props.modelValue === 'number')

const blank = computed(() => {
  if (props.emptyValue !== undefined) return props.emptyValue
  return isNumber.value ? 0 : ''
})

function isEmptyValue(v) {
  return v == null || v === '' || (isNumber.value && Number(v) === 0 && Number(blank.value) === 0)
}

const isEmpty = computed(() => isEmptyValue(props.modelValue) && !props.allowCustom)

function same(a, b) {
  if (isEmptyValue(a) && isEmptyValue(b)) return true
  return String(a) === String(b)
}

function coerce(v) {
  if (v === '' || v == null) return blank.value
  if (isNumber.value) {
    const n = Number(v)
    return Number.isFinite(n) ? n : blank.value
  }
  return String(v)
}

const selected = computed(() => {
  const hit = props.options.find((o) => same(o.value, props.modelValue))
  if (hit) return hit
  if (props.selectedOption && same(props.selectedOption.value, props.modelValue)) return props.selectedOption
  if (props.allowCustom && props.modelValue !== '' && props.modelValue != null) {
    return { value: props.modelValue, label: String(props.modelValue) }
  }
  return null
})

const displayLabel = computed(() => selected.value?.label || (props.allowCustom ? String(props.modelValue || '') : ''))

const filtered = computed(() => {
  if (props.remote) return props.options
  const q = query.value.trim().toLowerCase()
  if (!q) return props.options
  return props.options.filter((o) => {
    const hay = `${o.value ?? ''} ${o.label || ''} ${o.hint || ''} ${o.search || ''}`.toLowerCase()
    return hay.includes(q)
  })
})

function isSelected(opt) {
  return selected.value && same(opt.value, selected.value.value)
}

function emitValue(v) {
  emit('update:modelValue', v)
  emit('change', v)
}

function positionMenu() {
  const el = triggerEl.value
  if (!el) return
  const r = el.getBoundingClientRect()
  const maxH = 280
  const openUp = window.innerHeight - r.bottom < maxH && r.top > window.innerHeight - r.bottom
  menuStyle.value = {
    position: 'fixed',
    left: `${Math.max(8, r.left)}px`,
    width: `${Math.max(r.width, 220)}px`,
    zIndex: 80,
    ...(openUp
      ? { bottom: `${window.innerHeight - r.top + 6}px`, top: 'auto' }
      : { top: `${r.bottom + 6}px`, bottom: 'auto' }),
  }
}

function openPanel() {
  if (props.disabled) return
  open.value = true
  query.value = props.allowCustom ? String(props.modelValue || '') : ''
  const idx = filtered.value.findIndex((o) => same(o.value, props.modelValue))
  active.value = idx >= 0 ? idx : (props.clearable ? -1 : 0)
  positionMenu()
  nextTick(() => {
    positionMenu()
    queryEl.value?.focus()
    if (props.allowCustom) triggerEl.value?.select?.()
  })
}

function close() {
  open.value = false
  query.value = ''
}

function toggle() {
  if (open.value) close()
  else openPanel()
}

function pick(opt) {
  if (opt?.disabled) return
  emitValue(opt == null ? blank.value : coerce(opt.value))
  close()
}

function onCustomInput(ev) {
  query.value = ev.target.value
  open.value = true
  emitValue(ev.target.value)
  positionMenu()
}

function onKey(ev) {
  if (props.disabled) return
  if (!open.value && (ev.key === 'ArrowDown' || ev.key === 'Enter' || ev.key === ' ')) {
    if (ev.key === ' ' && props.allowCustom) return
    ev.preventDefault()
    openPanel()
    return
  }
  if (!open.value) return
  if (ev.key === 'Escape') {
    ev.preventDefault()
    close()
    return
  }
  if (ev.key === 'ArrowDown') {
    ev.preventDefault()
    const min = props.clearable ? -1 : 0
    const max = filtered.value.length - 1
    active.value = Math.min(max, Math.max(min, active.value + 1))
    return
  }
  if (ev.key === 'ArrowUp') {
    ev.preventDefault()
    const min = props.clearable ? -1 : 0
    active.value = Math.max(min, active.value - 1)
    return
  }
  if (ev.key === 'Enter') {
    ev.preventDefault()
    if (active.value === -1 && props.clearable) pick(null)
    else if (filtered.value[active.value]) pick(filtered.value[active.value])
    else if (props.allowCustom) close()
  }
}

function onDoc(ev) {
  if (!open.value) return
  const t = ev.target
  if (rootEl.value?.contains(t)) return
  if (t?.closest?.('.search-select-menu')) return
  close()
}

function onWin() {
  if (open.value) positionMenu()
}

watch(query, (q) => {
  if (props.remote) emit('search', q.trim())
})

watch(filtered, () => {
  if (active.value >= filtered.value.length) active.value = filtered.value.length ? 0 : (props.clearable ? -1 : 0)
})

watch(open, (v) => {
  if (v) {
    document.addEventListener('mousedown', onDoc)
    window.addEventListener('resize', onWin)
    window.addEventListener('scroll', onWin, true)
  } else {
    document.removeEventListener('mousedown', onDoc)
    window.removeEventListener('resize', onWin)
    window.removeEventListener('scroll', onWin, true)
  }
})

onBeforeUnmount(() => {
  document.removeEventListener('mousedown', onDoc)
  window.removeEventListener('resize', onWin)
  window.removeEventListener('scroll', onWin, true)
})
</script>
