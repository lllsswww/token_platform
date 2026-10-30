<template>
  <section class="card">
    <div v-if="error" class="alert err">{{ error }}</div>
    <div v-if="notice" class="alert ok">{{ notice }}</div>

    <div class="toolbar">
      <Can cap="route.write">
        <button class="btn" type="button" @click="startCreate">新建映射</button>
      </Can>
    </div>

    <form v-if="editing" class="inset-form" @submit.prevent="save">
      <div class="hint-row">同一对外模型可以挂多条渠道。权重只参与加权轮询。租户留空是公共池，填写后仅该租户能走到这条渠道。成本系数只给成本选路用，不是客户售价。上游单价是元/百万 tokens，只进入成本账单。渠道「下架」会使该模型在校验闸返回 MODEL_OFFLINE，不是探活失败。状态为启用且渠道在线的对外模型，会同时出现在模型广场。</div>
      <div class="grid2">
        <div>
          <label>对外模型名 public_model</label>
          <input v-model="form.public_model" required placeholder="demo-model" :disabled="!!form.id" />
        </div>
        <div>
          <label>上游模型名 upstream_model</label>
          <input v-model="form.upstream_model" required placeholder="可与对外名不同" />
          <p v-if="upstreamHint" class="muted tiny">{{ upstreamHint }}</p>
          <div v-if="templateIDs.length" class="chip-row">
            <button v-for="id in templateIDs" :key="id" class="chip" type="button" @click="form.upstream_model = id">{{ id }}</button>
          </div>
        </div>
        <div>
          <label>渠道</label>
          <SearchSelect v-model="form.channel_id" :options="channelSelectOptions" required number placeholder="请选择" search-placeholder="搜索渠道" />
        </div>
        <div>
          <label>权重</label>
          <input v-model.number="form.weight" type="number" min="1" max="1000" required />
        </div>
        <div>
          <label>状态</label>
          <select v-model="form.status">
            <option value="enabled">启用</option>
            <option value="disabled">停用</option>
          </select>
        </div>
        <div>
          <label>租户 tenant_id</label>
          <input v-model="form.tenant_id" type="number" min="1" placeholder="空 = 公共池" />
        </div>
        <div>
          <label>成本系数 cost_coef</label>
          <input v-model="form.cost_coef" type="number" min="0" step="any" placeholder="空 = 不参与成本选路" />
        </div>
        <div>
          <label>上游输入单价（元 / 百万 tokens）</label>
          <input v-model="form.cost_input_price" type="number" min="0" step="any" placeholder="空 = 这条映射不计上游成本" />
        </div>
        <div>
          <label>上游输出单价（元 / 百万 tokens）</label>
          <input v-model="form.cost_output_price" type="number" min="0" step="any" placeholder="空 = 输出不计成本" />
        </div>
      </div>
      <div class="actions" style="margin-top: 14px;">
        <button class="btn secondary" type="button" @click="editing = false">取消</button>
        <button class="btn" type="submit" :disabled="saving">保存</button>
      </div>
    </form>

    <p class="muted tiny">启用且渠道在线的对外模型会进入模型广场，和客户看到的是同一份名单。</p>
    <div v-if="groups.length === 0 && !editing" class="muted">还没有映射。先建渠道，再把对外模型勾到一条或多条渠道上。</div>

    <article v-for="group in groups" :key="group.model" class="model-card">
      <header class="model-card-head">
        <div>
          <div class="mono model-title">{{ group.model }}</div>
          <div class="muted">{{ group.rows.length }} 条渠道 · 流量份额按公共池加本租户计算</div>
        </div>
        <Can cap="route.write">
          <button class="btn secondary btn-sm" type="button" @click="startAdd(group.model)">添加渠道</button>
        </Can>
      </header>
      <table>
        <thead>
          <tr>
            <th>渠道</th>
            <th>上游模型</th>
            <th>权重</th>
            <th>流量份额</th>
            <th>租户</th>
            <th>成本系数</th>
            <th>上游单价</th>
            <th>状态</th>
            <th v-if="canWrite">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in group.rows" :key="item.id">
            <td>
              <span class="name-with-dot">
                <span class="dot" :class="channelDot(item)"></span>
                {{ item.channel_name }}
              </span>
            </td>
            <td class="mono">{{ item.upstream_model }}</td>
            <td>
              <div v-if="canWeight" class="weight-ctl">
                <button class="btn secondary btn-sm" type="button" :disabled="item.weight <= 1" @click="nudge(item, -1)">−</button>
                <input
                  class="weight-input"
                  type="number"
                  min="1"
                  max="1000"
                  :value="item.weight"
                  @change="onWeightInput(item, $event)"
                />
                <button class="btn secondary btn-sm" type="button" :disabled="item.weight >= 1000" @click="nudge(item, 1)">+</button>
              </div>
              <span v-else class="mono">{{ item.weight }}</span>
            </td>
            <td>
              <div class="share">
                <div class="meter"><span :style="{ width: sharePct(item, group) + '%' }"></span></div>
                <span class="muted">{{ sharePct(item, group) }}%</span>
              </div>
            </td>
            <td>{{ tenantText(item) }}</td>
            <td class="mono">{{ item.cost_coef == null ? '—' : item.cost_coef }}</td>
            <td class="mono tiny">{{ upstreamPriceText(item) }}</td>
            <td><span class="badge" :class="item.status === 'enabled' ? 'on' : 'off'">{{ item.status === 'enabled' ? '启用' : '停用' }}</span></td>
            <td v-if="canWrite">
              <button class="btn link" type="button" @click="startEdit(item)">编辑</button>
              <button class="btn link" type="button" @click="remove(item)">删除</button>
            </td>
          </tr>
        </tbody>
      </table>
    </article>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api'
import { hasCap } from '../auth'
import Can from '../components/Can.vue'
import SearchSelect from '../components/SearchSelect.vue'
import { channelOptions } from '../select-options'
import { fromMillionPrice, toMillionPrice } from '../token-price'

const items = ref([])
const channels = ref([])
const providers = ref([])
const tenants = ref([])
const error = ref('')
const notice = ref('')
const editing = ref(false)
const saving = ref(false)
const canWrite = computed(() => hasCap('route.write'))
const canWeight = computed(() => hasCap('route.write') || hasCap('route.weight.write'))
const form = reactive(emptyForm())
const attachTo = ref('')

function emptyForm() {
  return {
    id: null,
    public_model: '',
    upstream_model: '',
    channel_id: 0,
    status: 'enabled',
    weight: 1,
    tenant_id: '',
    cost_coef: '',
    cost_input_price: '',
    cost_output_price: '',
  }
}

function upstreamPriceText(item) {
  const inn = item.cost_input_price ? toMillionPrice(item.cost_input_price) : ''
  const out = item.cost_output_price ? toMillionPrice(item.cost_output_price) : ''
  if (!inn && !out) return '—'
  return `入 ${inn || '0'} / 出 ${out || '0'}`
}

function storedPrice(listed) {
  const s = String(listed ?? '').trim()
  if (!s) return null
  return fromMillionPrice(s)
}

function tenantText(item) {
  if (!item.tenant_id) return '公共'
  const hit = tenants.value.find((t) => Number(t.id) === Number(item.tenant_id))
  return hit ? `${hit.name} (${item.tenant_id})` : String(item.tenant_id)
}

function sameTenant(row, tenantID) {
  return Number(row.tenant_id || 0) === Number(tenantID || 0)
}

const groups = computed(() => {
  const map = new Map()
  for (const item of items.value) {
    if (!map.has(item.public_model)) {
      map.set(item.public_model, { model: item.public_model, rows: [] })
    }
    const g = map.get(item.public_model)
    g.rows.push(item)
  }
  return [...map.values()]
})

const availableChannels = computed(() => {
  const taken = new Set(
    items.value
      .filter((r) => r.public_model === (form.public_model || attachTo.value) && r.id !== form.id && sameTenant(r, form.tenant_id))
      .map((r) => r.channel_id),
  )
  return channels.value.filter((ch) => !taken.has(ch.id) || ch.id === form.channel_id)
})
const pickedProvider = computed(() => {
  const ch = channels.value.find((c) => Number(c.id) === Number(form.channel_id))
  if (!ch?.provider_code) return null
  return providers.value.find((p) => p.code === ch.provider_code) || null
})
const templateIDs = computed(() => (pickedProvider.value && !pickedProvider.value.manual_upstream ? pickedProvider.value.models || [] : []))
const upstreamHint = computed(() => (pickedProvider.value?.manual_upstream ? '上游模型填接入点或厂商文档中的模型名。' : ''))
const channelSelectOptions = computed(() => channelOptions(availableChannels.value).map((o) => {
  const ch = availableChannels.value.find((c) => c.id === o.value)
  return { ...o, label: ch ? `${ch.name} (${ch.status})` : o.label }
}))

function channelDot(item) {
  const ch = channels.value.find((c) => c.id === item.channel_id)
  if (!ch) return 'gray'
  if (ch.status !== 'enabled' || item.status !== 'enabled') return 'gray'
  return ch.health?.color || 'gray'
}

function sharePct(item, group) {
  if (item.status !== 'enabled') return 0
  const mine = Number(item.tenant_id || 0)
  let total = 0
  for (const row of group.rows) {
    if (row.status !== 'enabled') continue
    const owner = Number(row.tenant_id || 0)
    if (owner !== 0 && owner !== mine) continue
    total += Math.max(1, row.weight || 1)
  }
  if (!total) return 0
  return Math.round((Math.max(1, item.weight || 1) / total) * 100)
}

async function load() {
  const routes = await api.listRoutes()
  items.value = routes.items || []
  const extra = []
  if (hasCap('channel.read')) {
    extra.push(api.listChannels().then((ch) => { channels.value = ch.items || [] }))
    extra.push(api.listChannelProviders().then((data) => { providers.value = data.items || [] }).catch(() => { providers.value = [] }))
  }
  if (hasCap('tenant.read')) extra.push(api.listTenants().then((ten) => { tenants.value = ten.items || [] }))
  await Promise.all(extra)
}

function startCreate() {
  notice.value = ''
  attachTo.value = ''
  Object.assign(form, emptyForm())
  editing.value = true
}

function startAdd(model) {
  notice.value = ''
  attachTo.value = model
  Object.assign(form, emptyForm(), {
    public_model: model,
    upstream_model: model,
    weight: 1,
  })
  editing.value = true
}

function startEdit(item) {
  notice.value = ''
  attachTo.value = item.public_model
  Object.assign(form, {
    id: item.id,
    public_model: item.public_model,
    upstream_model: item.upstream_model,
    channel_id: item.channel_id,
    status: item.status,
    weight: item.weight || 1,
    tenant_id: item.tenant_id || '',
    cost_coef: item.cost_coef == null ? '' : item.cost_coef,
    cost_input_price: item.cost_input_price ? toMillionPrice(item.cost_input_price) : '',
    cost_output_price: item.cost_output_price ? toMillionPrice(item.cost_output_price) : '',
  })
  editing.value = true
}

async function save() {
  saving.value = true
  error.value = ''
  notice.value = ''
  try {
    const tenantID = String(form.tenant_id ?? '').trim()
    const coef = String(form.cost_coef ?? '').trim()
    const body = {
      public_model: form.public_model,
      upstream_model: form.upstream_model,
      channel_id: form.channel_id,
      status: form.status,
      weight: Number(form.weight) || 1,
      tenant_id: tenantID === '' || Number(tenantID) <= 0 ? null : Number(tenantID),
      cost_coef: coef === '' || Number.isNaN(Number(coef)) ? null : Number(coef),
      cost_input_price: storedPrice(form.cost_input_price),
      cost_output_price: storedPrice(form.cost_output_price),
    }
    if (form.id) await api.updateRoute(form.id, body)
    else await api.createRoute(body)
    editing.value = false
    notice.value = '已保存，网关将在数秒内拉取新快照'
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}

async function persistWeight(item, weight) {
  const next = Math.min(1000, Math.max(1, weight))
  error.value = ''
  try {
    await api.updateRoute(item.id, {
      public_model: item.public_model,
      upstream_model: item.upstream_model,
      channel_id: item.channel_id,
      status: item.status,
      weight: next,
      tenant_id: item.tenant_id || null,
      cost_coef: item.cost_coef == null ? null : item.cost_coef,
      cost_input_price: item.cost_input_price || null,
      cost_output_price: item.cost_output_price || null,
    })
    item.weight = next
  } catch (e) {
    error.value = e.message
    await load()
  }
}

async function nudge(item, delta) {
  await persistWeight(item, (item.weight || 1) + delta)
}

async function onWeightInput(item, ev) {
  const n = Number(ev.target.value)
  await persistWeight(item, Number.isFinite(n) ? n : item.weight)
}

async function remove(item) {
  if (!confirm(`删除「${item.public_model} → ${item.channel_name}」？`)) return
  error.value = ''
  notice.value = ''
  try {
    await api.deleteRoute(item.id)
    notice.value = '已删除'
    await load()
  } catch (e) {
    error.value = e.message
  }
}

onMounted(async () => {
  try { await load() } catch (e) { error.value = e.message }
})
</script>
