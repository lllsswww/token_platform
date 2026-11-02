<template>
  <section class="card">
    <div class="toolbar">
      <label class="inline-filter grow">
        搜索
        <input v-model="keyword" placeholder="输入模型名称" autocomplete="off" />
      </label>
      <button class="btn secondary" type="button" @click="filtersOpen = !filtersOpen">{{ filtersOpen ? '收起筛选器' : '展开筛选器' }}</button>
    </div>
    <div v-if="filtersOpen" class="filter-pop">
      <button
        v-for="tag in tagChoices"
        :key="tag"
        type="button"
        class="chip"
        :class="{ on: activeTags.includes(tag) }"
        @click="toggleTag(tag)"
      >{{ tag }}</button>
      <button v-if="activeTags.length" class="btn link" type="button" @click="activeTags = []">清除</button>
    </div>
    <p v-if="error" class="alert err">{{ error }}</p>
    <p v-if="loading" class="muted">正在加载已启用的映射模型…</p>
    <p v-else-if="!shown.length" class="empty-art">没有符合条件的模型。</p>
    <template v-else>
      <p v-if="!canTry" class="muted tiny">客户在体验中心用 Key 调用。管理端只查看同一份已启用名单。</p>
      <div class="model-grid">
        <component
          :is="canTry ? 'button' : 'div'"
          v-for="item in shown"
          :key="item.id"
          class="model-card"
          :class="{ static: !canTry }"
          :type="canTry ? 'button' : undefined"
          @click="open(item)"
        >
          <div class="model-card-top">
            <strong class="model-name">{{ item.id }}</strong>
            <span v-if="item.price" class="tag plain">{{ item.price }}</span>
          </div>
          <p class="model-blurb">{{ item.blurb }}</p>
          <div class="tag-row">
            <span v-for="tag in item.tags" :key="tag" class="tag">{{ tag }}</span>
          </div>
        </component>
      </div>
    </template>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { gatewayURL } from '../api'
import { hasCap, isTenantScope } from '../auth'
import { loadMappedModelMeta, loadMappedPrices } from '../mapped-models'
import { meterListed, millionPriceLabel } from '../token-price'
import { billUnitLabel } from '../bill-unit'

const router = useRouter()
const keyword = ref('')
const filtersOpen = ref(false)
const activeTags = ref([])
const items = ref([])
const error = ref('')
const loading = ref(false)
const canTry = computed(() => isTenantScope() && hasCap('playground.execute'))

const tagChoices = computed(() => {
  const set = new Set()
  for (const item of items.value) item.tags.forEach((tag) => set.add(tag))
  return [...set]
})

const shown = computed(() => {
  const q = keyword.value.trim().toLowerCase()
  return items.value.filter((item) => {
    if (q && !item.id.toLowerCase().includes(q) && !item.blurb.toLowerCase().includes(q)) return false
    if (activeTags.value.length && !activeTags.value.every((tag) => item.tags.includes(tag))) return false
    return true
  })
})

function toggleTag(tag) {
  activeTags.value = activeTags.value.includes(tag)
    ? activeTags.value.filter((item) => item !== tag)
    : [...activeTags.value, tag]
}

function tagsOf(id, modality) {
  if (modality === 'image') return ['视觉']
  if (modality === 'video') return ['视频']
  if (modality === 'speech') return ['音频']
  if (modality === 'embedding') return ['向量']
  if (modality === 'completion') return ['补全']
  const name = String(id || '').toLowerCase()
  const tags = []
  if (/code|coder/.test(name)) tags.push('Coder')
  if (/moe/.test(name)) tags.push('MoE')
  if (/embed/.test(name)) tags.push('向量')
  if (/reason|think|r1/.test(name)) tags.push('推理')
  if (/tool/.test(name)) tags.push('工具')
  if (/long|1m|128k|256k/.test(name)) tags.push('长文本')
  if (!tags.length) tags.push('对话')
  return tags
}

function money(v) {
  return millionPriceLabel(v)
}

function destination(item) {
  if (item.modality === 'video') return '/studio/video'
  if (item.modality === 'image') return '/studio/image'
  if (item.modality === 'speech') return '/studio/speech'
  if (item.modality === 'embedding' || item.modality === 'completion') return '/api-guide'
  return '/studio/chat'
}

function priceLine(row) {
  const unit = String(row.bill_unit || '')
  if (unit && Number(row.unit_price) > 0) return `${row.unit_price} 元/${billUnitLabel(unit) || unit}`
  const inn = Number(row.input_price) > 0 ? `入 ${money(row.input_price)}` : ''
  const cacheRaw = meterListed(row.rules, 'cache_read')
  const cache = cacheRaw !== '' ? `缓存 ${cacheRaw} 元/百万` : ''
  const out = Number(row.output_price) > 0 ? `出 ${money(row.output_price)}` : ''
  return [inn, cache, out].filter(Boolean).join(' · ')
}

function open(item) {
  if (!canTry.value) return
  router.push({ path: destination(item), query: { model: item.id } })
}

onMounted(async () => {
  loading.value = true
  const map = new Map()
  function add(id, extra) {
    const key = String(id || '').trim()
    if (!key) return
    const prev = map.get(key) || { id: key, modality: extra.modality || 'chat', blurb: '管理端已启用的映射模型。', tags: tagsOf(key, extra.modality), price: '' }
    map.set(key, { ...prev, ...extra, id: key, tags: extra.tags || prev.tags })
  }
  try {
    for (const row of await loadMappedModelMeta()) add(row.id, { modality: row.modality || 'chat', tags: tagsOf(row.id, row.modality || 'chat') })
  } catch (e) {
    error.value = e.message
  }
  try {
    for (const row of await loadMappedPrices()) {
      if (!map.has(row.public_model)) continue
      add(row.public_model, { price: priceLine(row) })
    }
  } catch (e) {
    if (!error.value) error.value = e.message
  }
  const key = sessionStorage.getItem('playground_key') || ''
  if (key) {
    try {
      const res = await fetch(`${gatewayURL}/v1/models`, { headers: { Authorization: `Bearer ${key}` } })
      const data = await res.json().catch(() => ({}))
      if (res.ok) {
        const callable = new Set((data.data || []).map((row) => row.id).filter(Boolean))
        for (const item of map.values()) {
          if (callable.has(item.id)) item.tags = [...new Set([...item.tags, '当前 Key 可调用'])]
        }
      }
    } catch {
      /* mapped models stay listed without the key */
    }
  }
  items.value = [...map.values()].sort((a, b) => a.id.localeCompare(b.id))
  loading.value = false
})
</script>
