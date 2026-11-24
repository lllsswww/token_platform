<template>
  <div v-if="searchState.open" class="dlg-mask gs-mask" @mousedown.self="closeSearch">
    <div class="gs" role="dialog" aria-modal="true" aria-label="快速搜索" data-gs @keydown="onKeydown">
      <div class="gs-input">
        <input
          ref="input"
          v-model="query"
          type="text"
          role="combobox"
          aria-expanded="true"
          aria-controls="gs-list"
          :aria-activedescendant="active >= 0 ? 'gs-opt-' + active : undefined"
          :placeholder="placeholder"
          autocomplete="off"
          spellcheck="false"
          data-gs-input
        />
        <kbd aria-hidden="true">Esc</kbd>
      </div>
      <ul id="gs-list" class="gs-list" role="listbox" aria-label="搜索结果">
        <li
          v-for="(r, i) in results"
          :id="'gs-opt-' + i"
          :key="r.id"
          role="option"
          class="gs-item"
          :class="{ on: i === active }"
          :aria-selected="i === active"
          :data-kind="r.kind"
          data-gs-result
          @mousemove="active = i"
          @click="go(r)"
        >
          <span class="gs-kind">{{ KIND_LABEL[r.kind] }}</span>
          <span class="gs-title">{{ r.title }}</span>
          <span v-if="r.sub" class="gs-sub">{{ r.sub }}</span>
        </li>
      </ul>
      <p v-if="busy" class="gs-note" data-gs-busy>正在查找租户和商品…</p>
      <p v-else-if="!results.length" class="gs-note" data-gs-empty>没有找到「{{ query.trim() }}」。试试页面名称、租户名或商品编码。</p>
      <p v-if="failed.length" class="gs-note gs-warn" data-gs-failed>{{ failed.join('、') }}暂时没有查到，其余结果不受影响。</p>
      <p class="gs-foot" aria-hidden="true">↑ ↓ 选择 · Enter 打开 · Esc 关闭</p>
    </div>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { hasAny, hasCap, session } from '../auth'
import { closeSearch, searchState } from '../composables/useGlobalSearch'
import {
  KIND_LABEL, looksLikeRequestID, matchSKUs, moveSelection, rankPages, requestResult, skuResult, tenantResult,
} from '../global-search'
import { menuVisible, registry } from '../ui-registry'

const router = useRouter()
const input = ref(null)
const query = ref('')
const active = ref(0)
const remote = ref([])
const failed = ref([])
const busy = ref(false)

const DEBOUNCE_MS = 250
const SKU_CACHE_MS = 60000
let timer = 0
let seq = 0
let skuCache = { at: 0, items: [] }

const portal = computed(() => session.data_scope?.type === 'tenant')
const placeholder = computed(() => (portal.value ? '搜索页面' : '搜索页面、租户、商品编码，或粘贴请求编号'))

const pages = computed(() => registry.filter((p) =>
  p.path !== '/forbidden' && hasAny(p.caps) && menuVisible(p, session.data_scope?.type)))

const trimmed = computed(() => query.value.trim())

const results = computed(() => {
  const out = []
  if (!portal.value && hasCap('trace.read') && looksLikeRequestID(trimmed.value)) out.push(requestResult(trimmed.value))
  out.push(...rankPages(trimmed.value, pages.value, { portal: portal.value }))
  out.push(...remote.value)
  return out
})

watch(results, (list) => {
  if (active.value >= list.length) active.value = list.length ? 0 : -1
  if (active.value < 0 && list.length) active.value = 0
})

watch(() => searchState.open, async (open) => {
  clearTimeout(timer)
  seq += 1
  if (!open) return
  query.value = ''
  remote.value = []
  failed.value = []
  busy.value = false
  active.value = 0
  await nextTick()
  input.value?.focus()
})

watch(query, (text) => {
  clearTimeout(timer)
  seq += 1
  remote.value = []
  failed.value = []
  active.value = 0
  const q = text.trim()
  // nothing to wait for: an empty box, a customer, or an account that can read
  // neither tenants nor SKUs
  if (!q || portal.value || !(hasCap('tenant.read') || (hasCap('sku.read') && q.length >= 2))) {
    busy.value = false
    return
  }
  busy.value = true
  const mine = seq
  timer = setTimeout(() => runRemote(q, mine), DEBOUNCE_MS)
})

async function loadSKUs() {
  if (Date.now() - skuCache.at < SKU_CACHE_MS) return skuCache.items
  const data = await api.listSKUs()
  skuCache = { at: Date.now(), items: data?.items || [] }
  return skuCache.items
}

// Tenants (server-side search) and SKUs (matched here, the list is small) are
// looked up together; one failing must not hide the other.
async function runRemote(q, mine) {
  const jobs = []
  if (hasCap('tenant.read')) {
    jobs.push({
      label: '租户',
      run: async () => ((await api.listTenants({ page: 1, page_size: 5, q, omit_closed: '1' }))?.items || []).map(tenantResult),
    })
  }
  if (hasCap('sku.read') && q.length >= 2) {
    jobs.push({
      label: '商品',
      run: async () => matchSKUs(await loadSKUs(), q).map(skuResult),
    })
  }
  const settled = await Promise.allSettled(jobs.map((j) => j.run()))
  if (mine !== seq) return // the user typed on; this answer is for an old query
  const found = []
  const missing = []
  settled.forEach((r, i) => {
    if (r.status === 'fulfilled') found.push(...r.value)
    else if (r.reason?.aborted !== true) missing.push(jobs[i].label)
  })
  remote.value = found
  failed.value = missing
  busy.value = false
}

function go(result) {
  if (!result) return
  closeSearch()
  router.push(result.to).catch(() => {})
}

function onKeydown(ev) {
  if (ev.key === 'Escape') {
    ev.preventDefault()
    closeSearch()
  } else if (ev.key === 'ArrowDown') {
    ev.preventDefault()
    active.value = moveSelection(active.value, 1, results.value.length)
  } else if (ev.key === 'ArrowUp') {
    ev.preventDefault()
    active.value = moveSelection(active.value, -1, results.value.length)
  } else if (ev.key === 'Enter') {
    if (ev.isComposing) return // choosing a Chinese character, not submitting
    ev.preventDefault()
    go(results.value[active.value])
  } else if (ev.key === 'Tab') {
    ev.preventDefault() // the dialog is one text box and a list
  }
}

onBeforeUnmount(() => {
  clearTimeout(timer)
  seq += 1
})
</script>
