<template>
  <section class="card">
    <p class="lead tight">Token 用对外模型名对价；GPU / 存储 / 网络用 <span class="mono">sku_code</span> 对已发布价格。按量填 <span class="mono">unit_price</span>（例如每 GPU·秒），包月也填单价。已发布价不能改、不能删（账本要按当时单价对账）。产品不卖了请「停售」：Freeze 不再取这份价，历史版本还在，也可以重新开售。</p>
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
        <input v-model="modelKeyword" list="price-filter-models" placeholder="输入过滤模型名" autocomplete="off" />
        <datalist id="price-filter-models">
          <option v-for="m in mappedModels" :key="'f-' + m" :value="m" />
        </datalist>
      </label>
    </div>
    <p v-if="!mappedModels.length" class="muted tiny">还没有映射模型。先到映射页登记对外名，这里的下拉才会有选项；也可以先手填一个名字。</p>

    <form v-if="editing" class="inset-form" @submit.prevent="save">
      <div class="grid2">
        <div>
          <label>对外模型</label>
          <SearchSelect
            v-model="form.public_model"
            :options="modelOptions"
            placeholder="Token 价格填映射里的对外名"
            search-placeholder="搜索或输入对外名"
            :required="!form.sku_code"
            :disabled="!!form.id"
            allow-custom
          />
          <p class="muted tiny" v-if="form.public_model && !isMapped(form.public_model) && !form.sku_code">
            这个名字还不在映射里。能存草稿，但客户端请求必须用同一个 model，否则对不上价。
          </p>
          <p class="muted tiny" v-else-if="isMapped(form.public_model)">已与映射中的对外模型对齐。</p>
        </div>
        <div>
          <label>SKU 编码</label>
          <input v-model="form.sku_code" :disabled="!!form.id" placeholder="sku-gpu-a100，资源商品必填" autocomplete="off" />
          <p class="muted tiny">目录里的商品用这个字段找生效价，不要在 SKU 上另写一份单价。</p>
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
        <div>
          <label>输入价 / 1K tokens</label>
          <input v-model="form.input_price" inputmode="decimal" placeholder="0.0020" />
        </div>
        <div>
          <label>输出价 / 1K tokens</label>
          <input v-model="form.output_price" inputmode="decimal" placeholder="0.0080" />
        </div>
        <div>
          <label>资源单价 unit_price</label>
          <input v-model="form.unit_price" inputmode="decimal" placeholder="GPU·秒或包月规格价" />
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
            <th class="num">输入价</th>
            <th class="num">输出价</th>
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
              <div class="muted tiny" v-if="item.sku_code">{{ item.sku_code }}</div>
            </td>
            <td class="num money">{{ formatMoney(item.input_price) }}</td>
            <td class="num money">{{ formatMoney(item.output_price) }}</td>
            <td class="num money">{{ item.unit_price ? formatMoney(item.unit_price) : '—' }}</td>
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

  <section class="card">
    <h2 class="section-label" style="margin-top:0;">全部版本</h2>
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>模型 / SKU</th>
            <th class="num">输入价</th>
            <th class="num">输出价</th>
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
              <div class="muted tiny" v-if="item.sku_code">{{ item.sku_code }}</div>
            </td>
            <td class="num money">{{ formatMoney(item.input_price) }}</td>
            <td class="num money">{{ formatMoney(item.output_price) }}</td>
            <td class="num money">{{ item.unit_price ? formatMoney(item.unit_price) : '—' }}</td>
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
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'
import SearchSelect from '../components/SearchSelect.vue'
import FlagMark from '../components/FlagMark.vue'
import { CURRENCY_OPTIONS, currencyMeta } from '../currency-options'
import { stringOptions } from '../select-options'

const currencyOptions = CURRENCY_OPTIONS
const modelOptions = computed(() => stringOptions(mappedModels.value))

const items = ref([])
const current = ref([])
const mappedModels = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const modelPick = ref('')
const modelKeyword = ref('')
const canPublish = computed(() => hasCap('price.publish'))
const form = reactive({ id: null, public_model: '', sku_code: '', currency: 'CNY', input_price: '', output_price: '', unit_price: '' })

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
  Object.assign(form, {
    id: null,
    public_model: modelPick.value || '',
    sku_code: '',
    currency: 'CNY',
    input_price: '',
    output_price: '',
    unit_price: '',
  })
  editing.value = true
}

function startEdit(item) {
  notice.value = ''
  Object.assign(form, {
    id: item.id,
    public_model: item.public_model,
    sku_code: item.sku_code || '',
    currency: item.currency || 'CNY',
    input_price: formatMoney(item.input_price),
    output_price: formatMoney(item.output_price),
    unit_price: item.unit_price ? formatMoney(item.unit_price) : '',
  })
  editing.value = true
}

function startFrom(item) {
  notice.value = '基于当前价新建草稿。发布后才会替换生效版本，历史价保留。'
  Object.assign(form, {
    id: null,
    public_model: item.public_model,
    sku_code: item.sku_code || '',
    currency: item.currency || 'CNY',
    input_price: formatMoney(item.input_price),
    output_price: formatMoney(item.output_price),
    unit_price: item.unit_price ? formatMoney(item.unit_price) : '',
  })
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  try {
    const body = {
      public_model: form.public_model.trim() || form.sku_code.trim(),
      sku_code: form.sku_code.trim(),
      currency: form.currency.trim() || 'CNY',
      input_price: form.input_price.trim() || '0',
      output_price: form.output_price.trim() || '0',
      unit_price: form.unit_price.trim(),
    }
    if (form.id) await api.updatePrice(form.id, body)
    else await api.createPrice(body)
    editing.value = false
    notice.value = '草稿已保存。发布后 Freeze / Charge 才会用到它。'
    await load()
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
