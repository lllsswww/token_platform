<template>
  <section class="card">
    <p class="lead tight">Token 标价按 <strong>元 / 百万 tokens</strong> 填写。GPU / 存储 / 网络请切到「资源商品」，从目录选 SKU，单价按该 SKU 的计费单位填写（例如每 GPU·秒、每 GB·月）。已发布价不能改、不能删。产品不卖了请「停售」：Freeze 不再取这份价，历史版本还在，也可以重新开售。</p>
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="toolbar">
      <button v-if="canPublish" class="btn" type="button" @click="startCreate">新建草稿</button>
      <label class="inline-filter">
        映射模型
        <SearchSelect
          v-model="modelPick"
          :options="modelOptions"
          placeholder="全部模型"
          search-placeholder="搜索对外模型名"
          clearable
          empty-label="全部模型"
          compact
          @change="onPickModel"
        />
      </label>
      <label class="inline-filter grow">
        关键词
        <input v-model="modelKeyword" list="price-filter-models" placeholder="输入过滤模型名或 SKU" autocomplete="off" />
        <datalist id="price-filter-models">
          <option v-for="m in mappedModels" :key="'f-' + m" :value="m" />
        </datalist>
      </label>
    </div>
    <p v-if="!mappedModels.length" class="muted tiny">还没有映射模型。先到映射页登记对外名，这里的下拉才会有选项；也可以先手填一个名字。</p>

    <form v-if="editing" class="inset-form" @submit.prevent="save">
      <div class="kind-switch" role="tablist" aria-label="价格类型">
        <button type="button" :class="{ 'is-on': form.kind === 'token' }" :disabled="!!form.id" @click="setKind('token')">模型 Token</button>
        <button type="button" :class="{ 'is-on': form.kind === 'resource' }" :disabled="!!form.id" @click="setKind('resource')">资源商品</button>
      </div>

      <div class="grid2">
        <div v-if="form.kind === 'token'">
          <label>对外模型</label>
          <SearchSelect
            v-model="form.public_model"
            :options="modelOptions"
            placeholder="Token 价格填映射里的对外名"
            search-placeholder="搜索或输入对外名"
            :required="form.kind === 'token'"
            :disabled="!!form.id"
            allow-custom
          />
          <p class="muted tiny" v-if="form.public_model && !isMapped(form.public_model)">
            这个名字还不在映射里。能存草稿，但客户端请求必须用同一个 model，否则对不上价。
          </p>
          <p class="muted tiny" v-else-if="isMapped(form.public_model)">已与映射中的对外模型对齐。</p>
        </div>
        <div v-else>
          <label>资源 SKU</label>
          <SearchSelect
            v-model="form.sku_code"
            :options="skuOptions"
            placeholder="从目录选择 GPU / 存储 / 网络"
            search-placeholder="搜索名称或 sku_code"
            :required="form.kind === 'resource'"
            :disabled="!!form.id"
            allow-custom
            @change="onSkuChange"
          />
          <p class="muted tiny" v-if="selectedSku">
            {{ typeLabel(selectedSku.resource_type) }} · {{ billLabel(selectedSku.billing_mode) }} · {{ billUnitLabel(selectedSku.bill_unit) }}。单价不在目录里填。
          </p>
          <p class="muted tiny" v-else-if="form.sku_code">
            目录里没有这个编码。能存草稿，选好单位以免填错口径。
          </p>
          <p class="muted tiny" v-else-if="!resourceSkus.length">
            还没有资源 SKU。可手填编码，或先到目录页上架 GPU / 存储 / 网络。
          </p>
          <p class="muted tiny" v-else>目录里的商品用这个字段找生效价，不要在 SKU 上另写一份单价。</p>
        </div>
        <div>
          <label>币种</label>
          <SearchSelect
            v-model="form.currency"
            :options="currencyOptions"
            placeholder="选择币种"
            search-placeholder="搜索币种、国家或代码"
            required
          />
          <p class="muted tiny">账户本阶段默认 CNY，也没有汇率表。选其他币种不会换算。</p>
        </div>
        <template v-if="form.kind === 'token'">
          <div>
            <label>输入价 / 百万 tokens</label>
            <input v-model="form.input_price" inputmode="decimal" placeholder="例如 1，即 1 元 / 百万 tokens" />
            <p class="muted tiny">按刊例填写。Freeze / Charge 仍按实际 token 数精确结算。</p>
          </div>
          <div>
            <label>输出价 / 百万 tokens</label>
            <input v-model="form.output_price" inputmode="decimal" placeholder="例如 4" />
          </div>
        </template>
        <div v-else>
          <label>资源单价 / {{ billUnitLabel(form.bill_unit) || '计费单位' }}</label>
          <div class="price-amount">
            <input v-model="form.unit_price" inputmode="decimal" :placeholder="unitPlaceholder" required />
            <select v-model="form.bill_unit" :disabled="unitLocked" :title="unitLocked ? '单位来自目录 SKU' : '选择计费单位'">
              <option v-for="u in unitOptions" :key="u.value" :value="u.value">{{ u.label }}</option>
            </select>
          </div>
          <p class="muted tiny">{{ unitHint }}</p>
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存草稿</button>
      </div>
    </form>

    <h2 class="section-label">当前生效</h2>
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>模型 / SKU</th>
            <th class="num">输入价 / 百万</th>
            <th class="num">输出价 / 百万</th>
            <th class="num">资源单价</th>
            <th>币种</th>
            <th>版本</th>
            <th>状态</th>
            <th v-if="canPublish">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="filteredCurrent.length === 0">
            <td :colspan="canPublish ? 8 : 7" class="muted">没有匹配的生效价。网关 Freeze 找不到已发布价时会拒绝请求。</td>
          </tr>
          <tr v-for="item in filteredCurrent" :key="'cur-' + item.id">
            <td class="mono">
              {{ item.public_model }}
              <div class="muted tiny" v-if="item.sku_code">{{ skuRowHint(item) }}</div>
            </td>
            <td class="num money">{{ toMillionPrice(item.input_price) }}</td>
            <td class="num money">{{ toMillionPrice(item.output_price) }}</td>
            <td class="num money">
              <template v-if="item.unit_price">
                {{ formatMoney(item.unit_price) }}
                <div class="muted tiny" v-if="skuUnitLabel(item)">/ {{ skuUnitLabel(item) }}</div>
              </template>
              <template v-else>—</template>
            </td>
            <td class="muted">
              <span class="ccy-inline">
                <FlagMark :code="currencyMeta(item.currency).flag" />
                {{ item.currency }}
              </span>
            </td>
            <td class="mono">v{{ item.version }}</td>
            <td><span class="badge tone-available">生效</span></td>
            <td v-if="canPublish">
              <button class="btn link" type="button" @click="startFrom(item)">调价</button>
              <button class="btn link" type="button" @click="retire(item)">停售</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>

  <section ref="versionsCard" class="card versions-fold" :class="{ open: versionsOpen }">
    <h2 class="section-label versions-heading">
      <button
        type="button"
        class="versions-toggle"
        :aria-expanded="versionsOpen"
        aria-controls="price-versions"
        :aria-label="(versionsOpen ? '收起全部版本' : '展开全部版本') + '，' + versionSummary + (draftCount ? '，' + draftCount + ' 个草稿' : '')"
        @click="versionsOpen = !versionsOpen"
      >
        <span class="versions-title">全部版本</span>
        <span class="versions-rule" aria-hidden="true"></span>
        <span class="versions-summary">{{ versionSummary }}</span>
        <span v-if="draftCount" class="badge warn">{{ draftCount }} 草稿</span>
        <span class="versions-action">{{ versionsOpen ? '收起' : '展开' }}</span>
        <span class="fold-chevron" aria-hidden="true"></span>
      </button>
    </h2>
    <div id="price-versions" class="versions-panel" :inert="!versionsOpen">
      <div class="versions-panel-inner">
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>模型 / SKU</th>
            <th class="num">输入价 / 百万</th>
            <th class="num">输出价 / 百万</th>
            <th class="num">资源单价</th>
            <th>币种</th>
            <th>版本</th>
            <th>状态</th>
            <th v-if="canPublish">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="filteredItems.length === 0">
            <td :colspan="canPublish ? 8 : 7" class="muted">没有匹配的价格版本。</td>
          </tr>
          <tr v-for="item in filteredItems" :key="item.id">
            <td class="mono">
              {{ item.public_model }}
              <div class="muted tiny" v-if="item.sku_code">{{ skuRowHint(item) }}</div>
            </td>
            <td class="num money">{{ toMillionPrice(item.input_price) }}</td>
            <td class="num money">{{ toMillionPrice(item.output_price) }}</td>
            <td class="num money">
              <template v-if="item.unit_price">
                {{ formatMoney(item.unit_price) }}
                <div class="muted tiny" v-if="skuUnitLabel(item)">/ {{ skuUnitLabel(item) }}</div>
              </template>
              <template v-else>—</template>
            </td>
            <td class="muted">
              <span class="ccy-inline">
                <FlagMark :code="currencyMeta(item.currency).flag" />
                {{ item.currency }}
              </span>
            </td>
            <td class="mono">v{{ item.version }}</td>
            <td>
              <span class="badge" :class="statusTone(item.status)">{{ statusLabel(item.status) }}</span>
              <div class="muted tiny" v-if="item.effective_from">{{ formatTime(item.effective_from) }} 起</div>
            </td>
            <td v-if="canPublish">
              <button v-if="item.status === 'draft'" class="btn link" type="button" @click="startEdit(item)">编辑</button>
              <Can cap="price.publish">
                <button v-if="item.status === 'draft'" class="btn link" type="button" @click="publish(item)">发布</button>
              </Can>
              <button v-if="item.status === 'draft'" class="btn link" type="button" @click="removeDraft(item)">删除</button>
              <button v-if="item.status === 'published'" class="btn link" type="button" @click="startFrom(item)">以此新建草稿</button>
              <button v-if="item.status === 'retired'" class="btn link" type="button" @click="restore(item)">重新开售</button>
              <button v-if="item.status === 'retired'" class="btn link" type="button" @click="startFrom(item)">以此新建草稿</button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
      </div>
    </div>
  </section>
</template>

<script setup>
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'
import SearchSelect from '../components/SearchSelect.vue'
import FlagMark from '../components/FlagMark.vue'
import { CURRENCY_OPTIONS, currencyMeta } from '../currency-options'
import { stringOptions } from '../select-options'
import { fromMillionPrice, toMillionPrice } from '../token-price'
import { RESOURCE_BILL_UNITS, billUnitLabel, billUnitMeta, defaultBillUnit } from '../bill-unit'

const currencyOptions = CURRENCY_OPTIONS
const modelOptions = computed(() => stringOptions(mappedModels.value))

const items = ref([])
const current = ref([])
const mappedModels = ref([])
const skus = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const modelPick = ref('')
const modelKeyword = ref('')
const canPublish = computed(() => hasCap('price.publish'))
const form = reactive({
  id: null,
  kind: 'token',
  public_model: '',
  sku_code: '',
  currency: 'CNY',
  input_price: '',
  output_price: '',
  unit_price: '',
  bill_unit: 'gpu_second',
})

const resourceSkus = computed(() => skus.value.filter((s) => s.resource_type && s.resource_type !== 'token'))

const skuByCode = computed(() => {
  const map = new Map()
  for (const s of skus.value) {
    const code = String(s.sku_code || '').trim().toLowerCase()
    if (code) map.set(code, s)
  }
  return map
})

const skuOptions = computed(() => {
  const seen = new Set()
  const out = []
  for (const s of resourceSkus.value) {
    const code = String(s.sku_code || '').trim()
    if (!code || seen.has(code)) continue
    seen.add(code)
    out.push({
      value: code,
      label: s.name ? `${s.name}` : code,
      hint: `${code} · ${typeLabel(s.resource_type)} · ${billUnitLabel(s.bill_unit)}`,
      search: `${code} ${s.name || ''} ${s.resource_type || ''} ${s.bill_unit || ''}`,
    })
  }
  for (const row of [...items.value, ...current.value]) {
    const code = String(row.sku_code || '').trim()
    if (!code || seen.has(code)) continue
    const sku = findSku(code)
    if (sku?.resource_type === 'token') continue
    seen.add(code)
    out.push({
      value: code,
      label: code,
      hint: sku ? `${typeLabel(sku.resource_type)} · ${billUnitLabel(sku.bill_unit)}` : '价格里已有',
      search: code,
    })
  }
  return out
})

const selectedSku = computed(() => findSku(form.sku_code))
const unitLocked = computed(() => !!selectedSku.value)
const unitOptions = computed(() => {
  const list = [...RESOURCE_BILL_UNITS]
  const code = String(form.bill_unit || '').trim()
  if (code && !list.some((u) => u.value === code)) {
    list.push({ value: code, label: billUnitLabel(code) || code, hint: '' })
  }
  return list
})
const unitPlaceholder = computed(() => {
  const label = billUnitLabel(form.bill_unit)
  return label ? `例如每 ${label} 的单价` : '按量或包月规格价'
})
const unitHint = computed(() => {
  const meta = billUnitMeta(form.bill_unit)
  if (unitLocked.value) {
    return `${meta?.hint || ''} 单位来自目录 SKU，改单位请到目录页。`.trim()
  }
  return meta?.hint || '手填 SKU 时先选单位，避免把 GPU·秒和包月规格价填混。'
})

function findSku(code) {
  return skuByCode.value.get(String(code || '').trim().toLowerCase()) || null
}

function typeLabel(t) {
  return { token: 'Token', compute: 'GPU', storage: '存储', network: '网络' }[t] || t || ''
}

function billLabel(t) {
  return t === 'subscription' ? '包月按规格' : '按量'
}

function skuUnitLabel(item) {
  const sku = findSku(item.sku_code)
  if (sku?.bill_unit) return billUnitLabel(sku.bill_unit)
  return ''
}

function skuRowHint(item) {
  const sku = findSku(item.sku_code)
  if (sku) return `${item.sku_code} · ${typeLabel(sku.resource_type)}`
  return item.sku_code
}

function detectKind(item) {
  const sku = findSku(item.sku_code)
  if (sku) return sku.resource_type === 'token' ? 'token' : 'resource'
  if (String(item.sku_code || '').trim() && Number(item.unit_price || 0) > 0) return 'resource'
  return 'token'
}

function unitForItem(item) {
  const sku = findSku(item.sku_code)
  if (sku) return sku.bill_unit || defaultBillUnit(sku.resource_type, sku.billing_mode)
  return 'gpu_second'
}

function matchPrice(it) {
  const pick = modelPick.value.trim().toLowerCase()
  const key = modelKeyword.value.trim().toLowerCase()
  const n = String(it.public_model || '').toLowerCase()
  const sku = String(it.sku_code || '').toLowerCase()
  if (pick && n !== pick && sku !== pick) return false
  if (key && !n.includes(key) && !sku.includes(key)) return false
  return true
}

const filteredCurrent = computed(() => current.value.filter((it) => matchPrice(it)))
const filteredItems = computed(() => items.value.filter((it) => matchPrice(it)))
const draftCount = computed(() => filteredItems.value.filter((it) => it.status === 'draft').length)
const versionSummary = computed(() => {
  const n = filteredItems.value.length
  return n ? `${n} 条` : '没有匹配的版本'
})

const VERSIONS_OPEN_KEY = 'token-ops.prices.versions-open'
const versionsCard = ref(null)

function readVersionsOpen() {
  try {
    return localStorage.getItem(VERSIONS_OPEN_KEY) === '1'
  } catch {
    return false
  }
}

const versionsOpen = ref(readVersionsOpen())

watch(versionsOpen, (open) => {
  try {
    localStorage.setItem(VERSIONS_OPEN_KEY, open ? '1' : '0')
  } catch {
    /* 隐私模式写不进本地偏好时，仍按当前页的展开状态工作 */
  }
})

watch([modelPick, modelKeyword], ([pick, key]) => {
  if (String(pick || '').trim() || String(key || '').trim()) versionsOpen.value = true
})

function revealVersions() {
  versionsOpen.value = true
  nextTick(() => {
    versionsCard.value?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  })
}

function isMapped(name) {
  return mappedModels.value.includes(String(name || '').trim())
}

function formatMoney(v) {
  const n = Number(v)
  if (Number.isFinite(n)) return n.toFixed(4)
  return String(v || '0.0000')
}

function formatTime(iso) {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  const pad = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function statusLabel(status) {
  if (status === 'published') return '已发布'
  if (status === 'retired') return '已停售'
  return '草稿'
}

function statusTone(status) {
  if (status === 'published') return 'tone-available'
  return 'off'
}

function onPickModel() {
  if (modelPick.value) modelKeyword.value = ''
}

function setKind(kind) {
  if (form.id || form.kind === kind) return
  form.kind = kind
  if (kind === 'token') {
    form.sku_code = ''
    form.unit_price = ''
    form.bill_unit = 'gpu_second'
  } else {
    form.public_model = ''
    form.input_price = ''
    form.output_price = ''
  }
}

function onSkuChange() {
  const sku = findSku(form.sku_code)
  if (!sku) return
  form.bill_unit = sku.bill_unit || defaultBillUnit(sku.resource_type, sku.billing_mode)
}

function fillForm(item, id) {
  const kind = item ? detectKind(item) : 'token'
  Object.assign(form, {
    id: id ?? null,
    kind,
    public_model: item?.public_model || (kind === 'token' ? modelPick.value : '') || '',
    sku_code: item?.sku_code || '',
    currency: item?.currency || 'CNY',
    input_price: item ? toMillionPrice(item.input_price) : '',
    output_price: item ? toMillionPrice(item.output_price) : '',
    unit_price: item?.unit_price ? formatMoney(item.unit_price) : '',
    bill_unit: item ? unitForItem(item) : 'gpu_second',
  })
}

async function loadLookups() {
  const names = new Set()
  try {
    const data = await api.listRoutes()
    for (const row of data.items || []) {
      const name = String(row.public_model || '').trim()
      if (name) names.add(name)
    }
  } catch {
    /* price.read 不一定有 route.read，下面用已有价格名兜底 */
  }
  mappedModels.value = [...names].sort((a, b) => a.localeCompare(b))
  try {
    const data = await api.listSKUs()
    skus.value = data.items || []
  } catch {
    skus.value = []
  }
}

async function load() {
  error.value = ''
  const [all, cur] = await Promise.all([
    api.listPrices(),
    api.listPrices('current=1'),
  ])
  items.value = all.items || []
  current.value = cur.items || []
  const extra = new Set(mappedModels.value)
  for (const row of [...items.value, ...current.value]) {
    const name = String(row.public_model || '').trim()
    if (name) extra.add(name)
  }
  mappedModels.value = [...extra].sort((a, b) => a.localeCompare(b))
}

function startCreate() {
  notice.value = ''
  fillForm(null, null)
  editing.value = true
}

function startEdit(item) {
  notice.value = ''
  fillForm(item, item.id)
  editing.value = true
}

function startFrom(item) {
  notice.value = '基于当前价新建草稿。发布后才会替换生效版本，历史价保留。'
  fillForm(item, null)
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  try {
    if (form.kind === 'resource') {
      const sku = form.sku_code.trim()
      if (!sku) throw new Error('资源价格请选择或填写 SKU 编码')
      if (!form.unit_price.trim()) throw new Error('请填写资源单价')
    } else if (!form.public_model.trim()) {
      throw new Error('Token 价格请填写对外模型名')
    }
    const body = {
      public_model: form.kind === 'resource' ? form.sku_code.trim() : form.public_model.trim(),
      sku_code: form.sku_code.trim(),
      currency: form.currency.trim() || 'CNY',
      input_price: form.kind === 'token' ? fromMillionPrice(form.input_price) : '0',
      output_price: form.kind === 'token' ? fromMillionPrice(form.output_price) : '0',
      unit_price: form.kind === 'resource' ? form.unit_price.trim() : '',
    }
    if (form.id) await api.updatePrice(form.id, body)
    else await api.createPrice(body)
    editing.value = false
    notice.value = '草稿已保存。发布后 Freeze / Charge 才会用到它。'
    await load()
    revealVersions()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function publish(item) {
  error.value = ''
  notice.value = ''
  try {
    await api.publishPrice(item.id, { effective_from: new Date().toISOString() })
    notice.value = `${item.public_model} v${item.version} 已发布并立即生效。`
    await load()
    revealVersions()
  } catch (e) {
    error.value = e.message
  }
}

async function removeDraft(item) {
  if (!confirm(`删除草稿「${item.public_model} v${item.version}」？已发布的价格不能删。`)) return
  error.value = ''
  notice.value = ''
  try {
    await api.deletePrice(item.id)
    notice.value = '草稿已删除'
    await load()
  } catch (e) {
    error.value = e.message
  }
}

async function retire(item) {
  if (!confirm(`停售「${item.public_model}」当前生效价？网关将无法 Freeze，历史版本和已发生的扣费都保留。`)) return
  error.value = ''
  notice.value = ''
  try {
    await api.retirePrice(item.id)
    notice.value = `${item.public_model} 已停售。全部版本里可以重新开售，或再发一个新版本。`
    await load()
    revealVersions()
  } catch (e) {
    error.value = e.message
  }
}

async function restore(item) {
  error.value = ''
  notice.value = ''
  try {
    await api.restorePrice(item.id)
    notice.value = `${item.public_model} v${item.version} 已重新开售。`
    await load()
    revealVersions()
  } catch (e) {
    error.value = e.message
  }
}

onMounted(async () => {
  try {
    await loadLookups()
    await load()
  } catch (e) {
    error.value = e.message
  }
})
</script>

<style scoped>
.versions-fold:not(.open) {
  padding-bottom: 1.15rem;
}
.versions-heading {
  margin: 0;
  width: 100%;
}
.versions-heading::after {
  content: none;
}
.versions-toggle {
  display: flex;
  align-items: center;
  gap: 0.65rem;
  flex: 1;
  min-width: 0;
  width: 100%;
  margin: 0;
  padding: 0.2rem 0.35rem;
  border: 0;
  border-radius: 0.7rem;
  background: transparent;
  color: inherit;
  font: inherit;
  cursor: pointer;
  text-align: left;
}
.versions-toggle:hover {
  background: rgba(23, 25, 30, 0.045);
}
.versions-title {
  flex-shrink: 0;
}
.versions-rule {
  flex: 1;
  min-width: 1.25rem;
  height: 1px;
  background: linear-gradient(90deg, var(--line), transparent);
}
.versions-summary,
.versions-action {
  flex-shrink: 0;
  font-style: normal;
  font-weight: 550;
  letter-spacing: 0;
  color: var(--muted);
  font-size: 0.75rem;
}
.versions-action {
  color: var(--accent);
}
.versions-toggle .badge {
  flex-shrink: 0;
  font-style: normal;
  letter-spacing: 0;
}
.fold-chevron {
  width: 0.45rem;
  height: 0.45rem;
  border-right: 2px solid currentColor;
  border-bottom: 2px solid currentColor;
  transform: rotate(-45deg);
  transition: transform 0.35s var(--ease);
  margin-right: 0.15rem;
  flex-shrink: 0;
  opacity: 0.7;
}
.versions-fold.open .fold-chevron {
  transform: rotate(45deg);
}
.versions-panel {
  display: grid;
  grid-template-rows: 0fr;
  transition: grid-template-rows 0.35s var(--ease);
}
.versions-fold.open .versions-panel {
  grid-template-rows: 1fr;
}
.versions-panel-inner {
  overflow: hidden;
  min-height: 0;
}
.versions-fold.open .versions-panel-inner {
  padding-top: 0.85rem;
}
@media (prefers-reduced-motion: reduce) {
  .versions-panel,
  .fold-chevron {
    transition: none;
  }
}
</style>
